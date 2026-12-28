package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"debug/buildinfo"
	"encoding/binary"
	"io"
	"io/fs"
	"regexp"
	"strings"
)

const manifest = "OCTACT-MANIFEST.sha256"
const maxTotal = 160 << 20

var assetName = regexp.MustCompile(`^desktop/assets/[a-zA-Z0-9_.-]+\.(js|css)$`)
var deviceName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9]|lpt[1-9])\.`)

func program(system string) string {
	if system == "windows" {
		return "octact-cli.exe"
	}
	return "octact"
}
func allowed(name, exe string) bool {
	switch name {
	case exe, manifest, "LICENSE", "THIRD_PARTY_NOTICES.txt", "SBOM.json", "desktop/index.html", "desktop/octact-mark.svg":
		return true
	}
	return len(name) <= 160 && assetName.MatchString(name) && !deviceName.MatchString(strings.TrimPrefix(name, "desktop/assets/"))
}

type files map[string][]byte
type hashes map[string]string

func index(data []byte, exe string) (hashes, error) {
	h, e := parse(data)
	if e != nil {
		return nil, e
	}
	seen := map[string]bool{}
	for name := range h {
		key := strings.ToLower(name)
		if name == manifest || !allowed(name, exe) || seen[key] {
			return nil, errInvalid
		}
		seen[key] = true
		if strings.HasSuffix(name, ".js") {
			seen["js"] = true
		}
		if strings.HasSuffix(name, ".css") {
			seen["css"] = true
		}
	}
	if !seen["js"] || !seen["css"] {
		return nil, errInvalid
	}
	for _, name := range []string{exe, "LICENSE", "THIRD_PARTY_NOTICES.txt", "SBOM.json", "desktop/index.html", "desktop/octact-mark.svg"} {
		if h[name] == "" {
			return nil, errInvalid
		}
	}
	h[manifest] = digest(data)
	return h, nil
}

func limit(name, exe string) int64 {
	switch name {
	case exe:
		return 96 << 20
	case manifest:
		return 32 << 10
	default:
		return 16 << 20
	}
}

func unpack(data []byte, system string) (files, error) {
	if len(data) > maxArchive {
		return nil, errInvalid
	}
	exe := program(system)
	out := files{}
	left := int64(maxTotal)
	take := func(name string, mode fs.FileMode, size int64, r io.Reader) error {
		if !allowed(name, exe) || out[name] != nil || len(out) >= 65 || !mode.IsRegular() || mode&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0 || size <= 0 || size > left || size > limit(name, exe) {
			return errInvalid
		}
		if name != exe && mode&0111 != 0 || system != "windows" && name == exe && mode&0100 == 0 {
			return errInvalid
		}
		left -= size
		b, e := io.ReadAll(io.LimitReader(r, size+1))
		if e != nil || int64(len(b)) != size {
			return errInvalid
		}
		out[name] = b
		return nil
	}
	raw := bytes.NewReader(data)
	if system == "windows" {
		// Reject ZIP64, comments, multi-disk and oversized central directories
		// before archive/zip allocates one File per record.
		if len(data) < 22 || !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
			return nil, errInvalid
		}
		end := data[len(data)-22:]
		le := binary.LittleEndian
		if string(end[:4]) != "PK\x05\x06" || le.Uint32(end[4:]) != 0 || le.Uint16(end[20:]) != 0 || le.Uint16(end[10:]) > 65 || le.Uint16(end[8:]) != le.Uint16(end[10:]) || le.Uint32(end[12:]) > 65536 || uint64(le.Uint32(end[12:]))+uint64(le.Uint32(end[16:])) != uint64(len(data)-22) {
			return nil, errInvalid
		}
		z, e := zip.NewReader(raw, int64(len(data)))
		if e != nil || len(z.File) != int(le.Uint16(end[10:])) {
			return nil, errInvalid
		}
		for _, f := range z.File {
			if f.Flags&1 != 0 || f.UncompressedSize64 > maxTotal || f.Comment != "" {
				return nil, errInvalid
			}
			r, e := f.Open()
			if e != nil {
				return nil, errInvalid
			}
			e = take(f.Name, f.Mode(), int64(f.UncompressedSize64), r)
			if r.Close() != nil || e != nil {
				return nil, errInvalid
			}
		}
	} else {
		g, e := gzip.NewReader(raw)
		if e != nil {
			return nil, errInvalid
		}
		defer g.Close()
		g.Multistream(false)
		bounded := &io.LimitedReader{R: g, N: maxTotal + 1<<20}
		tr := tar.NewReader(bounded)
		for {
			h, e := tr.Next()
			if e == io.EOF {
				break
			}
			if e != nil || h.Typeflag != tar.TypeReg || h.Linkname != "" || len(h.PAXRecords) > 0 || take(h.Name, h.FileInfo().Mode(), h.Size, tr) != nil {
				return nil, errInvalid
			}
		}
		tail, e := io.ReadAll(io.LimitReader(bounded, 65537))
		if e != nil || len(tail) > 65536 || len(bytes.Trim(tail, "\x00")) != 0 || bounded.N <= 0 || raw.Len() != 0 {
			return nil, errInvalid
		}
	}
	h, e := index(out[manifest], exe)
	if e != nil || len(h) != len(out) {
		return nil, errInvalid
	}
	for name, b := range out {
		if digest(b) != h[name] {
			return nil, errInvalid
		}
	}
	return out, nil
}

func target(data []byte, system, arch string) bool {
	info, e := buildinfo.Read(bytes.NewReader(data))
	if e != nil || info.Path != "octact/platform/"+system {
		return false
	}
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	return settings["GOOS"] == system && settings["GOARCH"] == arch && settings["CGO_ENABLED"] == "0"
}
