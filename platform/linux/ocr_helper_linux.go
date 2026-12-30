package main

import (
	"os"
	"path/filepath"
	"sync"

	"octact/core/ports"
)

func (platform) StartOCRHelper(dir string) (*ports.OCRPipe, error) {
	if !filepath.IsAbs(dir) {
		return nil, os.ErrInvalid
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	defer null.Close()
	stdin, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer stdin.Close()
	read, stdout, err := os.Pipe()
	if err != nil {
		write.Close()
		return nil, err
	}
	defer stdout.Close()
	files := []*os.File{stdin, stdout, null}
	exe := filepath.Join(dir, "octact-ocr-helper")
	stop, err := launchOCR(exe, dir, files)
	if err != nil {
		write.Close()
		read.Close()
		return nil, err
	}
	return &ports.OCRPipe{Reader: read, Writer: write, Stop: sync.OnceFunc(func() {
		stop()
		write.Close()
		read.Close()
	})}, nil
}

func launchOCR(exe, dir string, files []*os.File) (func(), error) {
	proc, err := os.StartProcess(exe, []string{exe}, &os.ProcAttr{Dir: dir, Env: []string{"LC_ALL=C", "OMP_NUM_THREADS=1"}, Files: files})
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() { _, _ = proc.Wait(); close(done) }()
	return func() { _ = proc.Kill(); <-done }, nil
}
