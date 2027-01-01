//go:build octact_native && octact_ice_lab && (darwin || linux)

package p3field

import (
	"context"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// Inherited pipes need not be registered with Go's poller. Never leave a
// goroutine in a blocking read/write or close a caller-owned descriptor.
func transfer(ctx context.Context, f *os.File, data []byte, write bool) (int, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	var total int
	for len(data) > 0 {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		var n int
		var opErr error
		err = raw.Control(func(fd uintptr) {
			n, opErr = transferOnce(ctx, int(fd), data, write)
		})
		if err != nil {
			return total, err
		}
		if opErr == unix.EAGAIN || opErr == unix.EINTR {
			continue
		}
		if opErr != nil {
			return total, opErr
		}
		if !write {
			if n == 0 {
				return 0, io.EOF
			}
			return n, nil
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
		total += n
		data = data[n:]
	}
	return total, nil
}

func transferOnce(ctx context.Context, fd int, data []byte, write bool) (n int, err error) {
	event := int16(unix.POLLIN)
	if write {
		event = unix.POLLOUT
	}
	ready, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: event}}, 20)
	if err != nil {
		return 0, err
	}
	if ready == 0 {
		return 0, unix.EAGAIN
	}
	// Readiness can change. Switch only for the syscall and restore even on
	// partial writes, preserving a launcher's original nonblocking mode.
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil {
		return 0, err
	}
	if flags&unix.O_NONBLOCK == 0 {
		if err = unix.SetNonblock(fd, true); err != nil {
			return 0, err
		}
		defer func() {
			if reset := unix.SetNonblock(fd, false); reset != nil {
				err = reset
			}
		}()
	}
	// Cancellation may have preceded readiness while Poll was asleep.
	// Check the actual deadline too, even if the timer has not run yet.
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
		return 0, context.DeadlineExceeded
	}
	if write {
		return unix.Write(fd, data)
	}
	return unix.Read(fd, data)
}

func (Host) ReadInput(ctx context.Context, f *os.File, p []byte) (int, error) {
	return transfer(ctx, f, p, false)
}
func (Host) WriteOutput(ctx context.Context, f *os.File, p []byte) (int, error) {
	return transfer(ctx, f, p, true)
}
