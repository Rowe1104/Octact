package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/node"
	p "octact/core/internal/protocol"
	"octact/core/internal/update"
	"octact/core/ports"
)

// Only desktop packages set these at link time. The CLI and headless builds
// neither use native resources nor create a WebView.
var DesktopHash, NativeHash string

func VerifiedResource(name, digest string) ([]byte, error) {
	info, e := os.Lstat(name)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return nil, p.Code("ERR_UNAVAILABLE")
	}
	data, e := os.ReadFile(name)
	if e != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return nil, p.Code("ERR_HASH_MISMATCH")
	}
	return data, nil
}

type Surface interface {
	Run(context.Context, []byte, func(string)) error
	Deliver(string)
	Prompt(context.Context, string, string) (string, bool)
}

type document struct {
	nonce      string
	last       uint64
	windowLast uint64
	busy       chan struct{}
	client     localapi.Runtime
}

var decimalID = regexp.MustCompile("^[1-9][0-9]{0,15}$")

func (d *document) receive(ctx context.Context, s Surface, line string) {
	if len(line) < 2 || len(line) > 16<<20 || ctx.Err() != nil {
		return
	}
	m, e := p.ParseStrictJSON([]byte(line[1:]), 16<<20)
	id, _ := m["id"].(string)
	n, _ := strconv.ParseUint(id, 10, 53)
	if line[0] == 'W' {
		if e != nil || len(m) != 4 || m["nonce"] != d.nonce || m["v"] != json.Number("1") || !decimalID.MatchString(id) || n <= d.windowLast || n > 9007199254740991 {
			return
		}
		d.windowLast = n
		action, _ := m["action"].(string)
		if host, ok := s.(interface{ Window(string) }); ok && slices.Contains([]string{"minimize", "maximize", "restore", "close", "light", "dark"}, action) {
			host.Window(action)
		}
		return
	}
	if e != nil || len(m) != 5 || m["nonce"] != d.nonce || m["v"] != json.Number("1") || !decimalID.MatchString(id) || n <= d.last || n > 9007199254740991 {
		return
	}
	d.last = n
	op, _ := m["op"].(string)
	argsObj, ok := m["args"].(p.Object)
	reply := func(result json.RawMessage, err error) {
		env := p.Object{"v": 1, "nonce": d.nonce, "id": id}
		if err != nil {
			env["error"] = p.Object{"code": err.Error()}
		} else {
			env["result"] = result
		}
		b, err := json.Marshal(env)
		if err == nil && ctx.Err() == nil {
			s.Deliver(string(b))
		}
	}
	if !ok || op == "" {
		reply(nil, p.ErrParams)
		return
	}
	select {
	case d.busy <- struct{}{}:
	default:
		reply(nil, p.ErrBusy)
		return
	}
	go func() {
		defer func() { <-d.busy }()
		raw, err := json.Marshal(argsObj)
		if err != nil {
			reply(nil, p.ErrParams)
			return
		}
		c, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		res, err := d.client.Call(c, "ui", op, raw)
		reply(res, err)
	}()
}

func DesktopDir() (string, error) {
	if len(os.Args) == 3 && os.Args[1] == "--instance-dir" && filepath.IsAbs(os.Args[2]) && filepath.Clean(os.Args[2]) == os.Args[2] {
		return os.Args[2], nil
	}
	if len(os.Args) != 1 {
		return "", p.ErrParams
	}
	return config.Home()
}

// Desktop opens the local v2 node engine on launch and shuts it down cleanly
// within 2 seconds when the desktop window closes.
func Desktop(h ports.Host, s Surface, dir, folder string) error {
	html, e := VerifiedResource(filepath.Join(folder, "workbench.html"), DesktopHash)
	if e != nil {
		return e
	}
	if updater, ok := h.(update.Native); ok {
		lock, e := GuardHelper(updater)
		if e != nil {
			return e
		}
		defer lock.Close()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	engine := node.New(h, dir, Version)
	if e = engine.Start(ctx); e != nil {
		return e
	}
	defer func() {
		cancel()
		deadline, done := context.WithTimeout(context.Background(), 2*time.Second)
		defer done()
		_ = engine.Stop(deadline)
	}()

	client, e := localapi.Client(h, dir)
	if e != nil {
		return e
	}
	var random [32]byte
	rand.Read(random[:])
	d := document{
		nonce:  base64.RawURLEncoding.EncodeToString(random[:]),
		busy:   make(chan struct{}, 16),
		client: client,
	}
	html = bytes.ReplaceAll(html, []byte("OCTACT_DOCUMENT_TOKEN"), []byte(d.nonce))
	return s.Run(ctx, html, func(line string) { d.receive(ctx, s, line) })
}
