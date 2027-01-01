package node

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

// File authority never comes from an RPC or a saved setting. Bind grants to
// paired identities, not mutable aliases. Pin upload descriptors at startup.
type lanGrant struct {
	peer, local, remote string
	upload              bool
}

type lanFiles struct {
	dir    ports.TransferDirectory
	grants map[lanGrant]*os.File
}

// Remote paths are literal grants. Accept canonical POSIX or drive-absolute
// paths, excluding share/device paths, streams and ambiguous components.
func remotePathOK(s string) bool {
	if !utf8.ValidString(s) || strings.ContainsRune(s, utf8.RuneError) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return false
	}
	drive := len(s) >= 3 && s[1] == ':' && (s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z')
	if drive {
		s = strings.ReplaceAll(s[2:], "\\", "/")
	}
	if !strings.HasPrefix(s, "/") || s == "/" || path.Clean(s) != s || strings.ContainsAny(s, "\\:") {
		return false
	}
	for part := range strings.SplitSeq(s[1:], "/") {
		if drive && (strings.TrimRight(part, " .") != part || strings.ContainsAny(part, `<>"|?*`)) {
			return false
		}
	}
	return true
}

func (e *Engine) StartLANFiles(parent context.Context, dir string, args []string) error {
	h, ok := e.native.(ports.LANFileHost)
	if !ok || !ports.StatusOnly(h) || e.lan == nil {
		return protocol.ErrUnavailable
	}
	if len(args) == 0 || len(args)%4 != 0 {
		return protocol.ErrParams
	}
	files := &lanFiles{grants: make(map[lanGrant]*os.File)}
	for len(args) != 0 {
		g := lanGrant{peer: args[1], local: args[2], remote: args[3]}
		switch args[0] {
		case "--upload":
			g.upload = true
		case "--download":
			g.local, g.remote = g.remote, g.local
		default:
			return protocol.ErrParams
		}
		if !config.ValidFingerprint(g.peer) || !remotePathOK(g.remote) || !ports.TransferLeaf(g.local) {
			return protocol.ErrParams
		}
		files.grants[g] = nil
		args = args[4:]
	}
	var err error
	files.dir, err = h.OpenTransferDirectory(dir, e.dir)
	if err != nil {
		return protocol.ErrIO
	}
	if err = e.start(parent, startOptions{files: files}); err != nil {
		files.close()
	}
	return err
}

func (f *lanFiles) bind(s *config.Store) error {
	for g := range f.grants {
		if peer, ok := s.Find(g.peer); !ok || peer.NodeID != g.peer {
			return protocol.Code("ERR_UNKNOWN_HOST")
		}
		if g.upload {
			file, err := f.dir.OpenSource(g.local)
			if os.IsNotExist(err) {
				return protocol.ErrNotFound
			}
			if err != nil {
				return protocol.ErrIO
			}
			f.grants[g] = file
		}
	}
	return nil
}

func (f *lanFiles) close() error {
	err := f.dir.Close()
	for _, src := range f.grants {
		if src != nil {
			err = errors.Join(err, src.Close())
		}
	}
	if err != nil {
		return protocol.ErrIO
	}
	return nil
}

func (e *Engine) transferLANFile(ctx context.Context, raw json.RawMessage) (value any, peer string, err error) {
	args, err := protocol.ParseObject(raw)
	if err != nil || len(args) != 4 {
		return nil, "", protocol.ErrParams
	}
	from, _ := args["from_host"].(string)
	to, _ := args["to_host"].(string)
	src, _ := args["from_path"].(string)
	dst, _ := args["to_path"].(string)
	if from == "" || to == "" || src == "" || dst == "" || (from == "local") == (to == "local") {
		return nil, "", protocol.ErrParams
	}
	g := lanGrant{peer: from, remote: src, local: dst}
	if from == "local" {
		g = lanGrant{peer: to, local: src, remote: dst, upload: true}
	}
	h, ok := e.store.Find(g.peer)
	if !ok {
		return nil, "", protocol.Code("ERR_UNKNOWN_HOST")
	}
	g.peer = h.NodeID
	file, ok := e.files.grants[g]
	if !ok {
		return nil, h.NodeID, protocol.ErrUnavailable
	}
	ctx, watch := watchTransfer(ctx, transferIdle, nil)
	defer func() {
		// Cancellation cannot revoke a completed PUT. Keep an ambiguous
		// receipt or a definite peer rejection even if cancellation races it.
		if err != nil && (!g.upload || err == errOffline || err == protocol.ErrCancelled) {
			switch {
			case context.Cause(ctx) == protocol.ErrTimeout || errors.Is(ctx.Err(), context.DeadlineExceeded):
				err = protocol.ErrTimeout
			case ctx.Err() != nil:
				err = protocol.ErrCancelled
			}
		}
		watch.stop()
	}()
	if ctx.Err() != nil {
		return nil, h.NodeID, protocol.ErrCancelled
	}
	var size int64
	var sum string
	fromMode, toMode := "lan", "local"
	if g.upload {
		// v2 PUT may replace an existing destination. Never take a target
		// filename from the caller or assume that a preflight check is atomic.
		dst += "/octact-" + rand.Text() + ".bin"
		fromMode, toMode = "local", "lan"
		// Revalidate the name and permissions. A moved or replaced source
		// must not inherit an earlier grant.
		current, openErr := e.files.dir.OpenSource(g.local)
		if openErr != nil {
			return nil, h.NodeID, protocol.ErrIO
		}
		defer current.Close()
		original, statErr := file.Stat()
		st, currentErr := current.Stat()
		if statErr != nil || currentErr != nil || !os.SameFile(original, st) {
			return nil, h.NodeID, protocol.ErrIO
		}
		size, sum, err = e.uploadLANFile(ctx, h, current, dst, watch)
	} else {
		size, sum, err = e.downloadLANFile(ctx, h, src, dst, watch)
	}
	if err != nil {
		return nil, h.NodeID, err
	}
	return result{
		"from_host": from, "from_path": src, "from_connection": fromMode,
		"to_host": to, "to_path": dst, "to_connection": toMode,
		"files": 1, "bytes": size, "sha256": sum, "is_dir": false, "transfer_protocol": "legacy",
	}, h.NodeID, nil
}

func (e *Engine) uploadLANFile(ctx context.Context, h config.Host, src *os.File, dst string, watch *transferWatch) (int64, string, error) {
	st, err := src.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return 0, "", protocol.ErrIO
	}
	if st.Size() > blockSize*maxBlocks {
		return 0, "", protocol.ErrLimit
	}
	pr, pw := io.Pipe()
	done := make(chan string, 1)
	go func() {
		// Independent offsets allow the same source on concurrent transfers.
		tw := tar.NewWriter(watchedWriter{pw, watch})
		digest := sha256.New()
		err := tw.WriteHeader(&tar.Header{Name: path.Base(dst), Size: st.Size(), Mode: 0600, Typeflag: tar.TypeReg})
		if err == nil {
			_, err = io.CopyN(io.MultiWriter(tw, digest), transferReader{ctx, io.NewSectionReader(src, 0, st.Size())}, st.Size())
		}
		if err == nil {
			err = writeTarCompleteMarker(tw, digest.Sum(nil))
		}
		if err == nil {
			err = tw.Close()
		}
		pw.CloseWithError(err)
		if err != nil {
			done <- ""
			return
		}
		done <- hex.EncodeToString(digest.Sum(nil))
	}()
	var mode string
	stats, err := e.pushRemoteFSStream(ctx, h, dst, false, pr, &mode)
	pr.Close()
	sum := <-done
	// The transport marks a lost PUT unknown as soon as it acquires a
	// connection. An interrupted archive cannot pass the v2 footer and EOF
	// checks. Once the writer finishes, only a receipt can settle the PUT.
	if err == protocol.ErrOutcomeUnknown && sum == "" && ctx.Err() != nil {
		return 0, "", protocol.ErrCancelled
	}
	if err != nil {
		switch err {
		case errAuth, errOffline, protocol.ErrTimeout, protocol.ErrOutcomeUnknown:
			return 0, "", err
		default:
			return 0, "", protocol.ErrIO
		}
	}
	if sum == "" || stats.Bytes != st.Size() || mode != "lan" {
		return 0, "", protocol.ErrOutcomeUnknown
	}
	return stats.Bytes, sum, nil
}

func (e *Engine) downloadLANFile(ctx context.Context, h config.Host, src, dst string, watch *transferWatch) (int64, string, error) {
	var mode string
	body, tree, err := e.openRemoteFSReader(ctx, h, src, &mode)
	if err != nil {
		return 0, "", err
	}
	defer body.Close()
	if tree || mode != "lan" {
		return 0, "", protocol.ErrParams
	}
	var n int64
	var sum string
	err = e.files.dir.Receive(ctx, dst, func(w io.Writer) error {
		n, sum, err = readLANFile(ctx, watchedBody{body, watch}, w)
		return err
	})
	if err == protocol.ErrLimit {
		return 0, "", err
	}
	if err != nil {
		return 0, "", protocol.ErrIO
	}
	body.accepted(n)
	return n, sum, nil
}

// Ignore all remote names and modes. Accept exactly one regular payload,
// a mandatory digest, both zero records and clean HTTP termination.
func readLANFile(ctx context.Context, r io.Reader, w io.Writer) (int64, string, error) {
	tr := tar.NewReader(r)
	hdr, err := tr.Next()
	if err != nil || hdr.Typeflag != tar.TypeReg || isTarCompleteMarker(hdr) {
		return 0, "", protocol.ErrIO
	}
	if hdr.Size > blockSize*maxBlocks {
		return 0, "", protocol.ErrLimit
	}
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, digest), transferReader{ctx, tr})
	if err != nil || n != hdr.Size {
		return 0, "", protocol.ErrIO
	}
	marker, err := tr.Next()
	sum := hex.EncodeToString(digest.Sum(nil))
	if err != nil || !isTarCompleteMarker(marker) || marker.PAXRecords[transferDigest] != sum || !completeFooter(r) {
		return 0, "", protocol.ErrIO
	}
	return n, sum, nil
}
