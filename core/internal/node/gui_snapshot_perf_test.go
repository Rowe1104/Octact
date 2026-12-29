package node

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

func perfWindow() ports.Window {
	return ports.Window{ID: "w", Session: "seat", PID: 7}
}

func readSnapshot(t testing.TB, e *Engine, w ports.Window, elems []ports.Element, opts SnapshotOptions) result {
	t.Helper()
	v, err := e.snapshotResult(w, elems, opts)
	if err != nil {
		t.Fatal(err)
	}
	return v.(result)
}

func TestSnapshotViewAndTruncation(t *testing.T) {
	e, w := &Engine{}, perfWindow()
	value := "确认 & Édit"
	elems := []ports.Element{
		{ID: "root", Name: "top"},
		{ID: "omit", Role: "pane"},
		{ID: "group", Parent: "root"},
		{ID: "edit", Parent: "group", Value: &value},
		{ID: "auto", Parent: "group", AutomationID: "ÉDIT_A"},
		{ID: "role", Role: "ÉditBox"},
		{ID: "name", Name: "Édit"},
	}
	opts := SnapshotOptions{scope: "a", Query: "édit", MaxElements: 4}
	v := readSnapshot(t, e, w, elems, opts)
	if v["delta"] != false || v["fallback"] != false || v["total"] != 6 || v["truncated"] != true || len(v["elements"].([]result)) != 4 {
		t.Fatal(v)
	}
	for i, id := range []string{"root", "group", "edit", "auto"} {
		if v["elements"].([]result)[i]["ref"] != id {
			t.Fatal(v)
		}
	}
	opts.Since = v["snapshot_id"].(string)
	opts.Query = "ÉDIT"
	*elems[3].Value = "取消"
	v = readSnapshot(t, e, w, elems, opts)
	if v["delta"] != true || !slices.Equal(v["removed"].([]string), []string{"edit"}) || !slices.Equal(v["positions"].([]int), []int{3}) || v["elements"].([]result)[0]["ref"] != "role" {
		t.Fatal(v)
	}
	v = readSnapshot(t, e, w, elems, SnapshotOptions{Query: "no matches"})
	if v["total"] != 0 || v["elements"].([]result) == nil {
		t.Fatal(v)
	}
	elems[0].Parent = "group"
	if got := snapshotView(elems, "取消"); len(got) != 3 {
		t.Fatal(got)
	}
	for _, n := range []int{-1, 10001} {
		if _, err := e.snapshotResult(w, elems, SnapshotOptions{MaxElements: n}); err != protocol.ErrParams {
			t.Fatal(err)
		}
	}
}

func TestSnapshotApplyDelta(t *testing.T) {
	e, w := &Engine{}, perfWindow()
	elems := []ports.Element{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e", Actions: []string{"expand"}}}
	opt := SnapshotOptions{scope: "peer"}
	full := readSnapshot(t, e, w, elems, opt)
	opt.Since = full["snapshot_id"].(string)
	same := readSnapshot(t, e, w, elems, opt)
	if same["delta"] != true || len(same["elements"].([]result)) != 0 || len(same["removed"].([]string)) != 0 || same["snapshot_id"] == opt.Since {
		t.Fatal(same)
	}
	// Branch from the original base, with updates, deletions and insertions.
	now := []ports.Element{{ID: "new"}, elems[0], {ID: "c", Parent: "a", Focused: true, Enabled: true}, elems[3], {ID: "e", Actions: []string{}}, {ID: "end"}}
	v := readSnapshot(t, e, w, now, opt)
	if v["delta"] != true || v["fallback"] != false || !slices.Equal(v["removed"].([]string), []string{"b"}) || !slices.Equal(v["positions"].([]int), []int{0, 2, 4, 5}) {
		t.Fatal(v)
	}
	changes := v["elements"].([]result)
	rows := slices.DeleteFunc(full["elements"].([]result), func(row result) bool {
		return slices.Contains(v["removed"].([]string), row["ref"].(string)) || slices.ContainsFunc(changes, func(edit result) bool { return edit["ref"] == row["ref"] })
	})
	for i, j := range v["positions"].([]int) {
		rows = slices.Insert(rows, j, changes[i])
	}
	want := readSnapshot(t, e, w, now, SnapshotOptions{})
	if !reflect.DeepEqual(rows, want["elements"]) {
		t.Fatal(rows)
	}
	opt.Since = v["snapshot_id"].(string)
	now[1], now[3] = now[3], now[1]
	fallback := readSnapshot(t, e, w, now, opt)
	if fallback["delta"] != false || fallback["fallback"] != true || len(fallback["elements"].([]result)) != len(now) {
		t.Fatal(fallback)
	}
	opt.Since = fallback["snapshot_id"].(string)
	gone := readSnapshot(t, e, w, nil, opt)
	if gone["delta"] != true || len(gone["removed"].([]string)) != len(now) {
		t.Fatal(gone)
	}
}

func TestSnapshotScopeAndExpiry(t *testing.T) {
	e, w := &Engine{}, perfWindow()
	ctx := withSnapshotScope(context.Background(), "local:client")
	opt := SnapshotOptions{scope: snapshotScope(ctx)}
	elems := []ports.Element{{ID: "r", Name: "read"}}
	base := readSnapshot(t, e, w, elems, opt)
	opt.Since = base["snapshot_id"].(string)
	check := func(e *Engine, w ports.Window, o SnapshotOptions, elems []ports.Element) result {
		t.Helper()
		v := readSnapshot(t, e, w, elems, o)
		if v["delta"] != false || v["fallback"] != true || v["removed"] != nil || len(v["elements"].([]result)) != len(elems) {
			t.Fatal(v)
		}
		return v
	}
	check(&Engine{}, w, opt, elems)
	for _, edit := range []func(*ports.Window, *SnapshotOptions){
		func(w *ports.Window, _ *SnapshotOptions) { w.Session = "another" },
		func(w *ports.Window, _ *SnapshotOptions) { w.PID++ },
		func(w *ports.Window, _ *SnapshotOptions) { w.ID = "another" },
		func(_ *ports.Window, o *SnapshotOptions) { o.scope = "remote:client" },
		func(_ *ports.Window, o *SnapshotOptions) { o.MaxElements = 1 },
		func(_ *ports.Window, o *SnapshotOptions) { o.Query = "read" },
		func(_ *ports.Window, o *SnapshotOptions) { o.Since = "missing" },
	} {
		win, o := w, opt
		edit(&win, &o)
		check(e, win, o, elems)
	}
	var untrusted SnapshotOptions
	if err := json.Unmarshal([]byte(`{"scope":"local:client"}`), &untrusted); err != nil {
		t.Fatal(err)
	}
	untrusted.Since = opt.Since
	if v := check(e, w, untrusted, elems); v["snapshot_id"] != nil {
		t.Fatal(v)
	}
	for _, bad := range [][]ports.Element{{{}}, {{ID: strings.Repeat("x", 257)}}, {elems[0], elems[0]}} {
		if v := check(e, w, opt, bad); v["snapshot_id"] != nil {
			t.Fatal(v)
		}
	}
	if readSnapshot(t, e, w, elems, opt)["delta"] != true {
		t.Fatal("base lost")
	}
	e.snapshots.history[0].expires = time.Now().Add(-time.Second)
	opt.Since = check(e, w, opt, elems)["snapshot_id"].(string)
	for range len(e.snapshots.history) {
		readSnapshot(t, e, w, elems, SnapshotOptions{scope: opt.scope})
	}
	check(e, w, opt, elems)
	elems[0].Bounds.End.Y = math.NaN()
	if _, err := e.snapshotResult(w, elems, opt); err != protocol.ErrIO {
		t.Fatal(err)
	}
}

func TestSnapshotConcurrentReaders(t *testing.T) {
	e, w := &Engine{}, perfWindow()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			opt := SnapshotOptions{scope: fmt.Sprint(i)}
			elems := []ports.Element{{ID: "a", Name: opt.scope}}
			for range 30 {
				v, err := e.snapshotResult(w, elems, opt)
				if err != nil {
					t.Error(err)
					return
				}
				r := v.(result)
				if r["delta"] == true && len(r["elements"].([]result)) != 0 || r["delta"] == false && len(r["elements"].([]result)) != 1 {
					t.Error(r)
					return
				}
				opt.Since = r["snapshot_id"].(string)
			}
		})
	}
	wg.Wait()
}
