// Command inspect checks the actual values linked into a cross-built executable.
// A misspelled or constant -X target can be silently ignored by the Go linker.
package main

import (
	"bytes"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"strings"
)

type image struct {
	symbols  map[string]uint64
	sections map[uint64][]byte
}

func must[T any](value T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return value
}

func load(path, system string) image {
	img := image{map[string]uint64{}, map[uint64][]byte{}}
	switch system {
	case "linux":
		f := must(elf.Open(path))
		defer f.Close()
		if f.Section(".dynamic") != nil || f.Section(".interp") != nil {
			log.Fatal("dynamic Linux binary")
		}
		for _, s := range must(f.Symbols()) {
			img.symbols[s.Name] = s.Value
		}
		for _, s := range f.Sections {
			if s.Addr != 0 && s.Type == elf.SHT_PROGBITS {
				img.sections[s.Addr] = must(s.Data())
			}
		}
	case "windows":
		f := must(pe.Open(path))
		defer f.Close()
		base := f.OptionalHeader.(*pe.OptionalHeader64).ImageBase
		for _, s := range f.Symbols {
			if s.SectionNumber > 0 {
				img.symbols[s.Name] = base + uint64(f.Sections[s.SectionNumber-1].VirtualAddress) + uint64(s.Value)
			}
		}
		for _, s := range f.Sections {
			if s.Size > 0 {
				img.sections[base+uint64(s.VirtualAddress)] = must(s.Data())
			}
		}
	case "darwin":
		f := must(macho.Open(path))
		defer f.Close()
		for _, s := range f.Symtab.Syms {
			img.symbols[strings.TrimPrefix(s.Name, "_")] = s.Value
		}
		for _, s := range f.Sections {
			if s.Offset != 0 && s.Size > 0 {
				img.sections[s.Addr] = must(s.Data())
			}
		}
	default:
		log.Fatal("unsupported OS")
	}
	return img
}

func (img image) at(addr, n uint64) []byte {
	for start, data := range img.sections {
		if addr >= start && n <= uint64(len(data)) && addr-start <= uint64(len(data))-n {
			return data[addr-start : addr-start+n]
		}
	}
	log.Fatalf("missing linked data at %x", addr)
	return nil
}

func (img image) check(name, want string) {
	symbol := "octact/core/app." + name
	addr, ok := img.symbols[symbol]
	if !ok {
		log.Fatal("missing variable " + symbol)
	}
	header := img.at(addr, 16)
	ptr := binary.LittleEndian.Uint64(header)
	size := binary.LittleEndian.Uint64(header[8:])
	if size != uint64(len(want)) || !bytes.Equal(img.at(ptr, size), []byte(want)) {
		log.Fatal("wrong value for " + symbol)
	}
}

func main() {
	if len(os.Args) != 6 {
		log.Fatal("inspect binary os arch version sha")
	}
	path, system, arch, tag, sha := os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5]
	info := must(buildinfo.ReadFile(path))
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	if info.GoVersion != "go1.27.5" || info.Path != "octact/platform/"+system ||
		settings["GOOS"] != system || settings["GOARCH"] != arch ||
		settings["CGO_ENABLED"] != "0" || settings["-trimpath"] != "true" {
		log.Fatal("unexpected Go target, toolchain or settings")
	}
	img := load(path, system)
	img.check("revision", sha)
	img.check("modified", "false")
	img.check("Version", tag)
	fmt.Println(system, arch, tag, sha)
}
