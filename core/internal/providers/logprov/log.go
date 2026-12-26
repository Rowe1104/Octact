// Package logprov reads a pinned file, never a pathname after admission.
package logprov

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"octact/core/internal/latch"
	"octact/core/internal/pathguard"
	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

const (
	method                    = "log.tail"
	stamp                     = "2006-01-02T15:04:05.000Z"
	scanLimit                 = 4 << 20
	followLimit               = 16 << 20
	ioError     protocol.Code = "ERR_IO"
)

var errFollowCap = errors.New("follow duration reached")

type Result struct {
	Lines     []string `json:"lines"`
	Truncated bool     `json:"truncated"`
}

// EmitLine writes one JSON line block. Honor cancellation and return only
// after acceptance by the bounded transport queue.
type EmitLine func(context.Context, string) error

type Provider struct {
	Guard      *pathguard.Guard
	Latch      *latch.Latch
	Generation uint64
	Lease      policy.Lease
}

func (p Provider) check(ctx context.Context) (*policy.Snapshot, error) {
	if p.Latch == nil {
		return nil, policy.ErrUnavailable
	}
	if err := p.Latch.Admit(p.Generation); err != nil {
		return nil, err
	}
	s, err := p.Lease.Check(method)
	if err != nil {
		return nil, err
	}
	return s, protocol.ContextError(ctx.Err())
}

type session struct {
	Provider
	pin       *pathguard.Pin
	file      ports.ReadFile
	high      int64
	match     func(string) bool
	decoder   *protocol.TextDecoder
	emit      EmitLine
	remaining int
	partial   string
	result    Result
}

func (s *session) recheck(ctx context.Context) error {
	if _, err := s.check(ctx); err != nil {
		return err
	}
	if s.pin.Recheck() != nil {
		return ioError
	}
	n, err := s.file.ReadSize()
	if err != nil || n < s.high || s.file.ID() != s.pin.ID() {
		return ioError
	}
	s.high = n
	_, err = s.check(ctx)
	return err
}

func filter(payload protocol.Object) (func(string) bool, error) {
	since, _ := payload["since"].(string)
	pattern, _ := payload["pattern"].(string)
	var re *regexp.Regexp
	if payload["regex"] == true {
		var err error
		re, err = regexp.Compile(pattern)
		if err != nil {
			return nil, protocol.ErrParams
		}
	}
	return func(line string) bool {
		if since != "" {
			if len(line) < len(stamp) || line[:len(stamp)] < since {
				return false
			}
			ts, err := time.Parse(stamp, line[:len(stamp)])
			if err != nil || ts.Format(stamp) != line[:len(stamp)] {
				return false
			}
		}
		if re != nil {
			return re.MatchString(line)
		}
		return strings.Contains(line, pattern)
	}, nil
}

// Tail assumes stream binding (if any) has already been verified. The
// parent deadline includes time spent in the runtime admission queue.
func (p Provider) Tail(ctx context.Context, raw []byte, emit EmitLine) (Result, error) {
	start := time.Now()
	payload, timeout, _, err := protocol.ProviderParams(raw, method)
	if err != nil {
		return Result{}, err
	}
	follow := payload["stream"] != nil
	var deadlineCause error
	if follow && timeout >= 300*time.Second {
		deadlineCause = errFollowCap
		timeout = 300 * time.Second
	}
	ctx, cancel := context.WithDeadlineCause(ctx, start.Add(timeout), deadlineCause)
	defer cancel()
	snap, err := p.check(ctx)
	if err != nil {
		return Result{}, err
	}
	if follow != (emit != nil) {
		return Result{}, protocol.ErrStream
	}
	if follow {
		watched, stop := p.Lease.Watch(ctx, method, func() error { return p.Latch.Admit(p.Generation) })
		defer stop()
		ctx = watched
	}
	s := session{Provider: p, emit: emit, remaining: followLimit, result: Result{Lines: []string{}}}
	s.match, err = filter(payload)
	if err != nil {
		return Result{}, err
	}
	encoding, _ := payload["encoding"].(string)
	s.decoder, err = protocol.NewTextDecoder(encoding)
	if err != nil {
		return Result{}, err
	}
	roots, globs := snap.ReadPaths()
	s.pin, err = p.Guard.PinRead(payload["path"].(string), roots, globs, false)
	if err != nil {
		return Result{}, err
	}
	defer s.pin.Close()
	s.file, err = s.pin.Reader()
	if err != nil {
		return Result{}, err
	}
	s.high, err = s.file.ReadSize()
	if err != nil || s.high < 0 {
		return Result{}, ioError
	}
	// Only the provider cap ends normally. An earlier parent deadline or
	// user cancellation must still be reported as such.
	err = s.read(ctx, protocol.Integer(payload["lines"].(json.Number)))
	if err != nil {
		if follow && context.Cause(ctx) == errFollowCap && err == protocol.Code("ERR_TIMEOUT") {
			s.result.Truncated = true
			return s.result, nil
		}
		return Result{}, err
	}
	return s.result, nil
}

func (s *session) read(ctx context.Context, count int) error {
	offset := s.high
	start := max(int64(0), offset-scanLimit)
	data := make([]byte, offset-start)
	if start > 0 {
		s.result.Truncated = true
		var head [3]byte
		if _, err := s.file.ReadAt(head[:], 0); err != nil {
			return ioError
		}
		enc, err := s.decoder.StartAtTail(head[:])
		if err != nil {
			return err
		}
		if _, err = s.file.ReadAt(data, start); err != nil {
			return ioError
		}
		// Skip the partial first line without decoding from a split code unit.
		if enc == "utf16le" || enc == "utf16be" {
			data = data[start%2:]
			found := false
			lf := []byte{10, 0}
			if enc == "utf16be" {
				lf = []byte{0, 10}
			}
			for len(data) >= 2 {
				hit := bytes.Equal(data[:2], lf)
				data = data[2:]
				if hit {
					found = true
					break
				}
			}
			if !found && s.emit != nil {
				return protocol.ErrLimit
			}
		} else {
			var found bool
			_, data, found = bytes.Cut(data, []byte{10})
			if !found && s.emit != nil {
				return protocol.ErrLimit
			}
		}
	} else if len(data) > 0 {
		if _, err := s.file.ReadAt(data, 0); err != nil {
			return ioError
		}
	}
	if err := s.recheck(ctx); err != nil {
		return err
	}
	decoded, err := s.decoder.Push(data, s.emit == nil)
	if err != nil {
		return err
	}
	lines := string(decoded)
	if s.emit != nil {
		i := strings.LastIndexByte(lines, '\n') + 1
		s.partial = lines[i:]
		if len(strings.TrimSuffix(s.partial, "\r")) > protocol.MaxLine {
			return protocol.ErrLimit
		}
		lines = lines[:i]
	}
	tail, err := s.selectLines(lines, count)
	if err != nil {
		return err
	}
	if s.emit == nil {
		s.result.Lines = tail
		return s.recheck(ctx)
	}
	for _, line := range tail {
		if err := s.send(ctx, line); err != nil || s.remaining == 0 {
			return err
		}
	}
	return s.follow(ctx, offset)
}

// Walk backwards to keep the most recent matching whole elements without
// allocating a slice for every newline in the scan window.
func (s *session) selectLines(text string, count int) ([]string, error) {
	lines := []string{}
	left, wire := 512<<10, protocol.ResultBudget-64
	for len(text) > 0 {
		text = strings.TrimSuffix(text, "\n")
		i := strings.LastIndexByte(text, '\n') + 1
		line := strings.TrimSuffix(text[i:], "\r")
		text = text[:i]
		if s.emit != nil && len(line) > protocol.MaxLine {
			return nil, protocol.ErrLimit
		}
		if !s.match(line) {
			continue
		}
		if len(lines) == count {
			s.result.Truncated = true
			break
		}
		if s.emit == nil {
			if len(line) > protocol.MaxLine {
				end := protocol.MaxLine
				for !utf8.RuneStart(line[end]) {
					end--
				}
				line = line[:end]
				s.result.Truncated = true
			}
			b, _ := json.Marshal(line)
			wire -= len(b) + 1
			left -= len(line)
			if left < 0 || wire < 0 {
				s.result.Truncated = true
				break
			}
		}
		lines = append(lines, line)
	}
	slices.Reverse(lines)
	return lines, nil
}

func (s *session) send(ctx context.Context, line string) error {
	if err := s.recheck(ctx); err != nil {
		return err
	}
	b, err := protocol.EncodeLogLine(line)
	if err != nil {
		return err
	}
	if len(b) > s.remaining {
		s.remaining = 0
		s.result.Truncated = true
		return nil
	}
	if err := s.emit(ctx, line); err != nil {
		if _, cause := s.check(ctx); cause != nil {
			return cause
		}
		return protocol.ErrStream
	}
	if _, err := s.check(ctx); err != nil {
		return err
	}
	s.remaining -= len(b)
	if s.remaining == 0 {
		s.result.Truncated = true
		return s.recheck(ctx)
	}
	return nil
}

func (s *session) follow(ctx context.Context, offset int64) error {
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	buf := make([]byte, 32<<10)
	for {
		if err := s.recheck(ctx); err != nil {
			return err
		}
		if offset == s.high {
			select {
			case <-ctx.Done():
			case <-tick.C:
			}
			continue
		}
		n, err := s.file.ReadAt(buf[:min(int64(len(buf)), s.high-offset)], offset)
		if err != nil || n == 0 {
			return ioError
		}
		offset += int64(n)
		block, err := s.decoder.Push(buf[:n], false)
		if err != nil {
			return err
		}
		rest := s.partial + string(block)
		for {
			line, after, found := strings.Cut(rest, "\n")
			if len(strings.TrimSuffix(line, "\r")) > protocol.MaxLine {
				return protocol.ErrLimit
			}
			if !found {
				s.partial = rest
				break
			}
			line = strings.TrimSuffix(line, "\r")
			if s.match(line) {
				if err := s.send(ctx, line); err != nil || s.remaining == 0 {
					return err
				}
			}
			rest = after
		}
	}
}
