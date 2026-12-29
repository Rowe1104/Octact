package update

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type progress func(downloaded, total, speed int64)
type meter struct {
	ctx            context.Context
	dst            io.Writer
	report         progress
	start, last    time.Time
	written, total int64
}

func (m *meter) Write(data []byte) (int, error) {
	if m.ctx.Err() != nil {
		return 0, networkError(m.ctx, m.ctx.Err())
	}
	n, err := m.dst.Write(data)
	if err != nil || n != len(data) {
		return n, errDisk
	}
	m.written += int64(n)
	if m.report != nil && time.Since(m.last) >= 200*time.Millisecond {
		m.last = time.Now()
		m.report(m.written, m.total, int64(float64(m.written)/max(time.Microsecond, m.last.Sub(m.start)).Seconds()))
	}
	return n, nil
}

func verifyFile(ctx context.Context, path string, s Status) (int64, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return 0, errDisk
	}
	if st.Size() <= 0 || st.Size() > maxArchive || s.TotalBytes > 0 && st.Size() != s.TotalBytes {
		return 0, errHash
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, errDisk
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return 0, errDisk
	}
	h := sha256.New()
	n, err := io.Copy(&meter{ctx: ctx, dst: h}, io.LimitReader(f, maxArchive+1))
	if ctx.Err() != nil {
		return 0, networkError(ctx, ctx.Err())
	}
	if err != nil {
		return 0, errDisk
	}
	if n != st.Size() || hex.EncodeToString(h.Sum(nil)) != s.SHA256 {
		return 0, errHash
	}
	return n, nil
}

// CLI download preserves its exclusive-create contract. The desktop manager
// may reuse an existing installer only after re-reading and hashing it.
func saveInstaller(ctx context.Context, c *http.Client, dir string, s Status, reuse bool, report progress) (string, error) {
	if dir == "" || !tagPattern.MatchString(s.Latest) || !hashPattern.MatchString(s.SHA256) || filepath.Base(s.AssetName) != s.AssetName {
		return "", errInvalid
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", errDisk
	}
	if reuse {
		if os.MkdirAll(dir, 0700) != nil {
			return "", errDisk
		}
		if st, e := os.Lstat(dir); e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", errDisk
		}
	}
	path := filepath.Join(dir, s.AssetName)
	if _, err = os.Lstat(path); err == nil {
		if !reuse {
			return "", os.ErrExist
		}
		_, err = verifyFile(ctx, path, s)
		return path, err
	} else if !os.IsNotExist(err) {
		return "", errDisk
	}
	res, err := request(ctx, c, downloads+s.Latest+"/"+s.AssetName, "")
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", errOffline
	}
	body, err := decoded(res)
	if err != nil {
		return "", err
	}
	size := s.TotalBytes
	if size == 0 {
		// Rate-limited checks only have SHA256SUMS. Require the CDN's length
		// for identity transfers. gzip carries its own checked uncompressed size.
		if !strings.EqualFold(res.Header.Get("Content-Encoding"), "gzip") {
			size = res.ContentLength
			if size <= 0 || size > maxArchive {
				return "", errHash
			}
		}
	}
	limit := size
	if limit == 0 {
		limit = maxArchive
	}
	part := path + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", errDisk
	}
	published := false
	defer func() {
		if !published {
			f.Close()
			os.Remove(part)
		}
	}()
	h := sha256.New()
	meter := &meter{ctx: ctx, dst: io.MultiWriter(f, h), total: size, report: report, start: time.Now()}
	n, err := io.Copy(meter, io.LimitReader(body, limit+1))
	if ctx.Err() != nil {
		return "", networkError(ctx, ctx.Err())
	}
	if err == errDisk {
		return "", errDisk
	}
	if err == io.ErrUnexpectedEOF || err == gzip.ErrChecksum {
		return "", errHash
	}
	if err != nil {
		return "", networkError(ctx, err)
	}
	if n == 0 || n > limit || size > 0 && n != size || hex.EncodeToString(h.Sum(nil)) != s.SHA256 {
		return "", errHash
	}
	if f.Sync() != nil || f.Close() != nil {
		return "", errDisk
	}
	if ctx.Err() != nil {
		return "", networkError(ctx, ctx.Err())
	}
	if reuse {
		if os.Rename(part, path) != nil {
			return "", errDisk
		}
		published = true
	} else {
		if err = os.Link(part, path); err != nil {
			return "", err
		}
	}
	return path, nil
}
