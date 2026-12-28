// Package update checks installer releases and downloads only on a local command.
// It is deliberately absent from all node and MCP dispatch tables.
package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	latest     = "https://api.github.com/repos/Rowe1104/Octact/releases/latest"
	downloads  = "https://github.com/Rowe1104/Octact/releases/download/"
	sums       = "SHA256SUMS"
	maxArchive = 96 << 20
)

var (
	errInvalid  = errors.New("ERR_UPDATE_INVALID · 发布来源、版本或完整性校验失败")
	errOffline  = errors.New("ERR_UNAVAILABLE · GitHub 无法访问")
	errTimedOut = errors.New("ERR_TIMEOUT · 请求超时或已取消")
	errLimited  = errors.New("ERR_LIMIT · GitHub 限流或拒绝访问，请稍后重试")
	errAbsent   = errors.New("ERR_UPDATE_NOT_FOUND · 尚无公开正式版或仓库不可访问")
	tagPattern  = regexp.MustCompile(`^v(0|[1-9][0-9]{0,17})\.(0|[1-9][0-9]{0,17})\.(0|[1-9][0-9]{0,17})$`)
	hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	cdnPath     = regexp.MustCompile(`^/github-production-release-asset/[0-9]+/[a-fA-F0-9-]+$`)
)

// Compare canonical decimal fields without machine-sized integer conversions.
func compare(a, b string) (int, error) {
	x, y := tagPattern.FindStringSubmatch(a), tagPattern.FindStringSubmatch(b)
	if x == nil || y == nil {
		return 0, errInvalid
	}
	for i := 1; i <= 3; i++ {
		if len(x[i]) < len(y[i]) {
			return -1, nil
		}
		if len(x[i]) > len(y[i]) {
			return 1, nil
		}
		if c := strings.Compare(x[i], y[i]); c != 0 {
			return c, nil
		}
	}
	return 0, nil
}

type asset struct {
	Name   string
	State  string
	Size   int64
	Digest string
	URL    string `json:"browser_download_url"`
}
type release struct {
	Tag               string `json:"tag_name"`
	Body              string
	Immutable         bool
	Draft, Prerelease *bool
	Assets            []asset
}

func installerName(kind, tag, system, arch string) string {
	ext := ".deb"
	if system == "windows" {
		ext = "-Setup.exe"
	}
	return "Octact-" + kind + "-" + tag + "-" + system + "-" + arch + ext
}

func archiveName(tag, system, arch string) string {
	return installerName("cli", tag, system, arch)
}

func desktopName(tag, system, arch string) string {
	return installerName("desktop", tag, system, arch)
}

func (r release) catalog() (map[string]asset, error) {
	if !r.Immutable || r.Draft == nil || *r.Draft || r.Prerelease == nil || *r.Prerelease || !tagPattern.MatchString(r.Tag) || strings.ContainsRune(r.Body, utf8.RuneError) {
		return nil, errInvalid
	}
	expected := map[string]bool{sums: true, "Octact-source-" + r.Tag + ".zip": true}
	for _, s := range []string{"windows", "linux"} {
		for _, a := range []string{"amd64", "arm64"} {
			expected[archiveName(r.Tag, s, a)] = true
			expected[desktopName(r.Tag, s, a)] = true
		}
	}
	return r.validateAssets(expected)
}

func (r release) validateAssets(expected map[string]bool) (map[string]asset, error) {
	items := map[string]asset{}
	for _, a := range r.Assets {
		if !expected[a.Name] || a.State != "uploaded" || a.Size <= 0 || a.Size > maxArchive || a.Name == sums && a.Size > 4096 || a.URL != downloads+r.Tag+"/"+a.Name || !strings.HasPrefix(a.Digest, "sha256:") || !hashPattern.MatchString(a.Digest[7:]) {
			return nil, errInvalid
		}
		delete(expected, a.Name)
		items[a.Name] = a
	}
	if len(expected) != 0 {
		return nil, errInvalid
	}
	return items, nil
}

func notes(body string) string {
	var b strings.Builder
	for _, c := range body {
		if b.Len() >= 2048 {
			b.WriteString("…")
			break
		}
		if c == '\n' || unicode.IsPrint(c) {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func redirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	if len(via) != 1 || !strings.HasPrefix(via[0].URL.String(), downloads) || u.Scheme != "https" || u.Host != "release-assets.githubusercontent.com" || u.User != nil || u.Fragment != "" || !cdnPath.MatchString(u.EscapedPath()) {
		return errInvalid
	}
	req.Header.Del("Referer")
	return nil
}

func github() *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DisableCompression: true, MaxResponseHeaderBytes: 64 << 10, ResponseHeaderTimeout: 15 * time.Second, TLSHandshakeTimeout: 10 * time.Second}, Timeout: 3 * time.Minute, CheckRedirect: redirect}
}

func get(ctx context.Context, c *http.Client, url string, max int64) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", url, nil)
	if e != nil {
		return nil, errInvalid
	}
	req.Header.Set("User-Agent", "Octact")
	resp, e := c.Do(req)
	if e != nil {
		if errors.Is(e, errInvalid) {
			return nil, errInvalid
		}
		if ctx.Err() != nil || errors.Is(e, context.DeadlineExceeded) {
			return nil, errTimedOut
		}
		return nil, errOffline
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 403, 429:
		return nil, errLimited
	case 404:
		if url == latest {
			return nil, errAbsent
		}
		return nil, errInvalid
	case 200:
	default:
		return nil, errOffline
	}
	if resp.ContentLength > max || resp.Header.Get("Content-Encoding") != "" {
		return nil, errInvalid
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if e != nil {
		if ctx.Err() != nil || errors.Is(e, context.DeadlineExceeded) {
			return nil, errTimedOut
		}
		return nil, errOffline
	}
	if int64(len(b)) > max {
		return nil, errInvalid
	}
	return b, nil
}

func check(ctx context.Context, c *http.Client) (release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var r release
	b, e := get(ctx, c, latest, 1<<20)
	if e != nil {
		return r, e
	}
	if !utf8.Valid(b) || json.Unmarshal(b, &r) != nil {
		return r, errInvalid
	}
	_, e = r.catalog()
	return r, e
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func download(ctx context.Context, c *http.Client, a asset) ([]byte, error) {
	b, e := get(ctx, c, a.URL, a.Size)
	if e != nil {
		return nil, e
	}
	if int64(len(b)) != a.Size || "sha256:"+digest(b) != a.Digest {
		return nil, errInvalid
	}
	return b, nil
}

func fetch(ctx context.Context, c *http.Client, r release, system, arch string) ([]byte, error) {
	return fetchNamed(ctx, c, r, archiveName(r.Tag, system, arch))
}

func fetchNamed(ctx context.Context, c *http.Client, r release, name string) ([]byte, error) {
	items, e := r.catalog()
	if e != nil {
		return nil, e
	}
	a, ok := items[name]
	if !ok {
		return nil, errInvalid
	}
	data, e := download(ctx, c, items[sums])
	if e != nil {
		return nil, e
	}
	hashes, e := parse(data)
	if e != nil || len(hashes) != len(items)-1 {
		return nil, errInvalid
	}
	for name, item := range items {
		if name != sums && "sha256:"+hashes[name] != item.Digest {
			return nil, errInvalid
		}
	}
	return download(ctx, c, a)
}

func parse(b []byte) (map[string]string, error) {
	if len(b) == 0 || len(b) > 32<<10 || b[len(b)-1] != '\n' {
		return nil, errInvalid
	}
	fields := map[string]string{}
	last := ""
	for line := range bytes.SplitSeq(b[:len(b)-1], []byte{'\n'}) {
		if len(line) < 67 || len(line) > 230 || string(line[64:66]) != "  " || !hashPattern.Match(line[:64]) || string(line[66:]) <= last || len(fields) >= 64 || bytes.ContainsAny(line[66:], " \r\t\\") {
			return nil, errInvalid
		}
		last = string(line[66:])
		fields[last] = string(line[:64])
	}
	return fields, nil
}

// Neither edition ever unpacks or executes a downloaded installer.
func Desktop(ctx context.Context, h Host, current string, args []string, out, diag io.Writer) int {
	return installerCommand(ctx, h, current, "desktop", args, out, diag)
}

func installerCommand(ctx context.Context, h Host, current, kind string, args []string, out, diag io.Writer) int {
	dir := ""
	if len(args) == 2 && args[0] == "download" && args[1] != "" {
		dir = args[1]
	} else if len(args) != 1 || args[0] != "check" {
		fmt.Fprintln(diag, "ERR_UPDATE_INVALID · 请用 "+program(runtime.GOOS)+" update check 或 update download <目录>，由系统安装程序完成升级")
		return 50
	}
	c := github()
	defer c.CloseIdleConnections()
	system, arch := h.Target()
	msg, err := installerUpdate(ctx, c, current, system, arch, kind, dir)
	if err != nil {
		fmt.Fprintln(diag, err)
		return 50
	}
	fmt.Fprintln(out, msg)
	return 0
}

func installerUpdate(ctx context.Context, c *http.Client, current, system, arch, kind, dir string) (string, error) {
	stable, err := check(ctx, c)
	if err != nil {
		return "", err
	}
	name := installerName(kind, stable.Tag, system, arch)
	items, err := stable.catalog()
	if err != nil {
		return "", err
	}
	item, ok := items[name]
	if !ok {
		return "", errAbsent
	}
	if current != "dev" {
		cmp, e := compare(current, stable.Tag)
		if e != nil || cmp > 0 {
			return "", errInvalid
		}
		if cmp == 0 && dir == "" {
			return "已是最新版本 " + current, nil
		}
	}
	if dir != "" {
		data, err := fetchNamed(ctx, c, stable, name)
		if err != nil {
			return "", err
		}
		path := filepath.Join(dir, name)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		_, err = file.Write(data)
		if err = errors.Join(err, file.Close()); err != nil {
			return "", err
		}
		return "已校验安装包，请手动安装 " + path + "\n" + item.Digest, nil
	}
	return "安装包 " + stable.Tag + " · 请核对 SHA256SUMS 并运行安装程序\n" + name + "\n" + item.Digest +
		"\nhttps://github.com/Rowe1104/Octact/releases/tag/" + stable.Tag, nil
}
