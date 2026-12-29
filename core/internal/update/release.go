package update

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	releases   = "https://github.com/Rowe1104/Octact/releases/"
	tagURL     = releases + "tag/"
	tagsAPI    = "https://api.github.com/repos/Rowe1104/Octact/releases/tags/"
	maxSums    = 32 << 10
	unverified = "因 GitHub 接口限流未能复核 immutable 标志"
)

var (
	errProxy  = errors.New("ERR_UPDATE_PROXY · 代理不可达或配置无效")
	errHash   = errors.New("ERR_UPDATE_HASH · SHA-256 或文件大小校验失败")
	errDisk   = errors.New("ERR_UPDATE_DISK · 无法读写安装包")
	errLaunch = errors.New("ERR_UPDATE_LAUNCH · 启动安装程序失败")
	errCancel = errors.New("ERR_CANCELLED · 已取消更新")
)

type limitError struct{ reset int64 }

func (e limitError) Error() string { return errLimited.Error() }
func (e limitError) Unwrap() error { return errLimited }

func networkError(ctx context.Context, err error) error {
	var proxy *url.Error
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return errCancel
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		return errTimedOut
	case errors.Is(err, errInvalid):
		return errInvalid
	case errors.Is(err, errProxy) || errors.As(err, &proxy) && strings.Contains(proxy.Err.Error(), "proxyconnect"):
		return errProxy
	}
	return errOffline
}

func request(ctx context.Context, c *http.Client, address, etag string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, errInvalid
	}
	req.Header.Set("User-Agent", "Octact")
	req.Header.Set("Accept-Encoding", "identity")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, networkError(ctx, err)
	}
	switch res.StatusCode {
	case 403, 429:
		res.Body.Close()
		reset, _ := strconv.ParseInt(res.Header.Get("X-RateLimit-Reset"), 10, 64)
		return nil, limitError{reset}
	case 404:
		res.Body.Close()
		return nil, errAbsent
	}
	return res, nil
}

// Limit and hash the decoded bytes, even if an intermediary ignored identity.
func decoded(res *http.Response) (io.Reader, error) {
	switch strings.ToLower(res.Header.Get("Content-Encoding")) {
	case "", "identity":
		return res.Body, nil
	case "gzip":
		gz, err := gzip.NewReader(res.Body)
		if err == nil {
			return gz, nil
		}
	}
	return nil, errInvalid
}

func readMetadata(ctx context.Context, res *http.Response, limit int64) ([]byte, error) {
	if res.StatusCode != 200 {
		return nil, errOffline
	}
	body, err := decoded(res)
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, networkError(ctx, err)
	}
	if int64(len(b)) > limit {
		return nil, errInvalid
	}
	return b, nil
}

func probeTag(ctx context.Context, c *http.Client) (string, error) {
	probe := *c
	probe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := request(ctx, &probe, releases+"latest", "")
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusFound {
		if res.StatusCode >= 500 {
			return "", errOffline
		}
		return "", errInvalid
	}
	location, err := res.Location()
	if err != nil {
		return "", errInvalid
	}
	tag, ok := strings.CutPrefix(location.String(), tagURL)
	if !ok || !tagPattern.MatchString(tag) {
		return "", errInvalid
	}
	return tag, nil
}

// Owned by one manager. Only a fully validated response can supply a 304.
type lookup struct {
	client             *http.Client
	kind, system, arch string
	cached             release
	etag               string
	reset              int64
}

func (q *lookup) metadata(ctx context.Context, tag, name string) (release, map[string]asset, error) {
	if q.reset > time.Now().Unix() {
		return release{}, nil, limitError{q.reset}
	}
	etag := ""
	if q.cached.Tag == tag {
		etag = q.etag
	}
	res, err := request(ctx, q.client, tagsAPI+tag, etag)
	if err != nil {
		return release{}, nil, err
	}
	defer res.Body.Close()
	var r release
	if res.StatusCode == 304 {
		if etag == "" {
			return r, nil, errInvalid
		}
		r = q.cached
	} else {
		data, err := readMetadata(ctx, res, 1<<20)
		if err != nil {
			return r, nil, err
		}
		if !utf8.Valid(data) || json.Unmarshal(data, &r) != nil {
			return r, nil, errInvalid
		}
	}
	if r.Tag != tag || !r.Immutable || r.Draft == nil || *r.Draft || r.Prerelease == nil || *r.Prerelease || strings.ContainsRune(r.Body, utf8.RuneError) {
		return r, nil, errInvalid
	}
	items, err := r.validateAssets(map[string]bool{name: true, sums: true})
	if err != nil {
		return r, nil, err
	}
	if res.StatusCode == 200 {
		q.etag = res.Header.Get("ETag")
		q.cached = r
	}
	return r, items, nil
}

func (q *lookup) check(ctx context.Context, current string, download bool) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	s := Status{Current: current}
	if (q.system != "windows" && q.system != "linux") || (q.arch != "amd64" && q.arch != "arm64") || (q.kind != "desktop" && q.kind != "cli") {
		return s, errInvalid
	}
	tag, err := probeTag(ctx, q.client)
	if err != nil {
		return s, err
	}
	s.Latest = tag
	if current != "dev" {
		cmp, err := compare(current, tag)
		if err != nil {
			return s, err
		}
		if cmp > 0 {
			s.State = "ahead"
			s.Message = "当前版本 " + current + " 高于最新正式版 " + tag
			return s, nil
		}
		if cmp == 0 && !download {
			s.State = "up_to_date"
			s.Message = "已是最新版本 " + tag
			return s, nil
		}
	}
	name := installerName(q.kind, tag, q.system, q.arch)
	r, items, err := q.metadata(ctx, tag, name)
	var limited limitError
	if errors.As(err, &limited) {
		q.reset = limited.reset
		if q.reset <= time.Now().Unix() {
			q.reset = time.Now().Add(time.Minute).Unix()
		}
		s.ImmutableUnverified = true
		s.RateLimitReset = q.reset
		s.Message = "已获取 SHA256SUMS，" + unverified
	} else if err != nil {
		return s, err
	}
	res, err := request(ctx, q.client, downloads+tag+"/"+sums, "")
	if err != nil {
		return s, err
	}
	defer res.Body.Close()
	b, err := readMetadata(ctx, res, maxSums)
	if err != nil {
		return s, err
	}
	if !s.ImmutableUnverified {
		a := items[sums]
		if int64(len(b)) != a.Size || "sha256:"+digest(b) != a.Digest {
			return s, errHash
		}
		s.ReleaseNotes = notes(r.Body)
		s.TotalBytes = items[name].Size
	}
	hashes, err := parse(b)
	if err != nil || !hashPattern.MatchString(hashes[name]) {
		return s, errInvalid
	}
	if !s.ImmutableUnverified && "sha256:"+hashes[name] != items[name].Digest {
		return s, errHash
	}
	s.AssetName = name
	s.SHA256 = hashes[name]
	s.State = "available"
	return s, nil
}

// ReleasePage constructs the only browser targets the native bridge accepts.
func ReleasePage(tag string) string {
	if tagPattern.MatchString(tag) {
		return tagURL + tag
	}
	return strings.TrimSuffix(releases, "/")
}
