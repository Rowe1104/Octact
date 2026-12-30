package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SHA-256 of the uncompressed stream in the verified original Setup:
// INSTALL.json including LF, followed by each file in inventory order.
// Never promote a local manifest, a version string or two matching EXEs
// alone to a trusted executable rollback target.
var legacyStreams = map[string]string{
	"cli v0.3.0 amd64":     "970d3b5dc47a378e3b7507e877aef12172a84aba3db12cb23b2d71c4a9938e54",
	"cli v0.3.0 arm64":     "c6b90008119ae9a1a757a833427b3185d176904fb59a21a60fc910347a68cea0",
	"desktop v0.3.0 amd64": "1a6fec08edc7c7f99bba2ce35e79d932eb40aad969cc98b9aa09990b619ee856",
	"desktop v0.3.0 arm64": "8be71ffd3d37c335a0821428e5d7621c8cd99a2b04d240d66006e08037a47452",
	"cli v0.4.0 amd64":     "a22e711b40d4daf9912c34464e54197c2c8680c11a7a5456afda01497d1893e4",
	"cli v0.4.0 arm64":     "c623ecf3ce77c9aaac829da46d5653051f78a89ef6cba42d9438294f9b001955",
	"desktop v0.4.0 amd64": "bd0c5e1213d357c05c0d354e276842887461826b2e8de6f5442e33cdcf451e40",
	"desktop v0.4.0 arm64": "81a7b67801d819ffc204b4b83ad744fb606c73c24e4d334c2d29d338a4f433b6",
	"cli v0.5.0 amd64":     "7e56d958765e1008910b22ce858dc5762b4b4a3e53c324c578d35352031f59b8",
	"cli v0.5.0 arm64":     "857b8897de01c54e9f76593629a8db84fbc78dd028878fa1291c5ff74c63274a",
	"desktop v0.5.0 amd64": "a3275ffa12899384add944fd8fa7bf6fa4f70f01e571080f780927e57faeb576",
	"desktop v0.5.0 arm64": "149e10b12eb188893329b0af650b55cc373f57540590c12d1d0586a37fb5b4ad",
}

var errUntrusted = errors.New("unrecognized flat installation")

func (s store) importFlat() (version, error) {
	var empty version
	root, e := os.OpenRoot(s.root)
	if e != nil {
		return empty, e
	}
	defer root.Close()
	read := func(key string, limit int64) ([]byte, error) {
		f, e := root.Open(filepath.FromSlash(key))
		if os.IsNotExist(e) {
			return nil, errUntrusted
		}
		if e != nil {
			return nil, e
		}
		defer f.Close()
		st, e := f.Stat()
		if e != nil {
			return nil, e
		}
		if !st.Mode().IsRegular() || st.Size() > limit {
			return nil, errUntrusted
		}
		return io.ReadAll(io.LimitReader(f, limit+1))
	}
	raw, e := read(inventory, 16384)
	if e != nil {
		return empty, e
	}
	var old struct {
		OctactInstaller string
		Files           [][]json.RawMessage
	}
	if json.Unmarshal(raw, &old) != nil || len(old.Files) > 64 {
		return empty, errUntrusted
	}
	fields := strings.Fields(old.OctactInstaller)
	if len(fields) != 5 || fields[1] != s.kind || fields[3] != runtime.GOARCH {
		return empty, errUntrusted
	}
	want := legacyStreams[strings.Join(fields[1:4], " ")]
	if want == "" {
		return empty, errUntrusted
	}
	m := manifest{OctactInstaller: old.OctactInstaller, Legacy: true}
	var stream bytes.Buffer
	stream.Write(raw)
	for _, pair := range old.Files {
		var f memberInfo
		if len(pair) != 2 || json.Unmarshal(pair[0], &f.Path) != nil || json.Unmarshal(pair[1], &f.Size) != nil || f.Size <= 0 || f.Size > 96<<20-int64(stream.Len()) || !member.MatchString(f.Path) || !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return empty, errUntrusted
		}
		if s.kind == "cli" && f.Path != "octact-cli.exe" {
			if f.Path == "SBOM.json" {
				f.Path = "resources/metadata/" + f.Path
			} else {
				f.Path = "resources/licenses/" + f.Path
			}
		}
		data, err := read(f.Path, f.Size)
		if err != nil {
			return empty, err
		}
		if int64(len(data)) != f.Size {
			return empty, errUntrusted
		}
		f.SHA256 = digest(data)
		m.Files = append(m.Files, f)
		stream.Write(data)
	}
	if digest(stream.Bytes()) != want {
		return empty, errUntrusted
	}
	index, e := json.Marshal(m)
	if e != nil {
		return empty, e
	}
	// The same full staging verifier and version probe as the incoming package.
	return s.stage(append(append(index, '\n'), stream.Bytes()[len(raw):]...))
}
