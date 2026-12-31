package node

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"io"
	"testing"
)

func TestLANFileArchive(t *testing.T) {
	for _, variant := range []string{"valid", "corrupt", "missing digest", "two files", "link", "no footer", "trailing"} {
		t.Run(variant, func(t *testing.T) {
			var b bytes.Buffer
			tw := tar.NewWriter(&b)
			h := &tar.Header{Name: "untrusted", Typeflag: tar.TypeReg, Size: 1, Mode: 0777}
			if variant == "link" {
				h.Typeflag = tar.TypeSymlink
				h.Size = 0
				h.Linkname = "outside"
			}
			add := func() {
				if err := tw.WriteHeader(h); err != nil {
					t.Fatal(err)
				}
				if h.Size != 0 {
					if _, err := tw.Write([]byte("x")); err != nil {
						t.Fatal(err)
					}
				}
			}
			add()
			if variant == "two files" {
				add()
			}
			sum := sha256.Sum256([]byte("x"))
			digest := sum[:]
			switch variant {
			case "corrupt":
				digest[0] ^= 1
			case "missing digest":
				digest = nil
			}
			if writeTarCompleteMarker(tw, digest) != nil || tw.Close() != nil {
				t.Fatal("archive")
			}
			if variant == "no footer" {
				b.Truncate(b.Len() - 512)
			}
			if variant == "trailing" {
				b.WriteByte(1)
			}
			n, _, err := readLANFile(t.Context(), &b, io.Discard)
			if (variant == "valid") != (err == nil) || err == nil && n != 1 {
				t.Fatal("unexpected archive decision", err)
			}
		})
	}
}

func TestLANFileRemoteGrants(t *testing.T) {
	for _, s := range []string{"/srv/中文 甲", `D:\传输\源`, "D:/目录"} {
		if !remotePathOK(s) {
			t.Error("rejected", s)
		}
	}
	for _, s := range []string{"", "relative", "/", "/a/../b", "/a/./b", "//host/path", "/a//b", "/a/", "/a\n", "/\xff", `\\host\path`, `C:foo`, `D:\a\..\b`, `D:\a\b:stream`, `D:\.. \b`} {
		if remotePathOK(s) {
			t.Error("accepted", s)
		}
	}
}
