package main

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"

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
	exe := filepath.Join(dir, "octact-ocr-helper.exe")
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
	job, err := newKillOnCloseJob()
	if err != nil {
		return nil, err
	}
	env, err := syscall.UTF16FromString("SystemRoot=" + os.Getenv("SystemRoot"))
	if err != nil {
		syscall.CloseHandle(syscall.Handle(job))
		return nil, err
	}
	pi, err := spawnWithJob(exe, syscall.EscapeArg(exe), dir, append(env, 0), files, job, 0, syscall.SW_HIDE)
	if err != nil {
		syscall.CloseHandle(syscall.Handle(job))
		return nil, err
	}
	defer syscall.CloseHandle(pi.Thread)
	stop := func() {
		syscall.CloseHandle(syscall.Handle(job))
		syscall.WaitForSingleObject(pi.Process, syscall.INFINITE)
		syscall.CloseHandle(pi.Process)
	}
	if n, _, e := resumeThread.Call(uintptr(pi.Thread)); uint32(n) == 0xffffffff {
		stop()
		return nil, e
	}
	return stop, nil
}
