package main

import (
	"io"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

// Keep the latest emergency receipt in a preallocated sector-aligned slot.
// The ordinary chained audit retains the history. Writing this slot must
// never require a cached-file flush or a new allocation on the volume.
type receiptSlot struct {
	*os.File
	mu sync.Mutex
}

const receiptSize = 4096

func (r *receiptSlot) Write(p []byte) (int, error) {
	if len(p) > receiptSize {
		return 0, io.ErrShortWrite
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var buf [receiptSize * 2]byte
	start := int((-uintptr(unsafe.Pointer(&buf[0]))) & (receiptSize - 1))
	block := buf[start : start+receiptSize]
	for i := range block {
		block[i] = ' '
	}
	copy(block, p)
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	if n, e := r.File.Write(block); e != nil || n != len(block) {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

func (h platform) OpenReceipt(path string) (io.WriteCloser, error) {
	ptr, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	const writeThrough = 0x80000000
	const noBuffering = 0x20000000
	handle, e := syscall.CreateFile(ptr, syscall.GENERIC_WRITE|syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_ALWAYS, writeThrough|noBuffering|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	r := &receiptSlot{File: os.NewFile(uintptr(handle), path)}
	info, e := r.Stat()
	if e != nil || h.CheckFile(path) != nil || info.Size() != 0 && info.Size() != receiptSize {
		r.Close()
		return nil, os.ErrPermission
	}
	if info.Size() == 0 {
		if _, e = r.Write(nil); e != nil {
			r.Close()
			return nil, e
		}
	}
	return r, nil
}
