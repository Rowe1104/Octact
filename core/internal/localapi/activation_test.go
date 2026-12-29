package localapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestActivationBudget(t *testing.T) {
	data := []byte(`{"action":"activate","window":"42","pid":5}`)
	parent, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	for _, tc := range []struct {
		args    []byte
		values  []string
		expired bool
	}{
		{data, nil, false},
		{data, []string{"4s"}, false},
		{data, []string{"0s"}, true},
		{data, []string{"invalid"}, true},
		{data, []string{"1s", "2s"}, true},
		{[]byte(`{"action":"click"}`), []string{"0s"}, false},
	} {
		h := http.Header{}
		for _, s := range tc.values {
			h.Add(activationBudgetHeader, s)
		}
		child, cancel := WithActivationBudget(parent, h, "gui_act", tc.args)
		end, _ := child.Deadline()
		limit, _ := parent.Deadline()
		if (child.Err() != nil) != tc.expired || end.After(limit) {
			t.Error(tc.values, child.Err())
		}
		cancel()
	}
}

func TestActivationLostReply(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()
	rt := Runtime{Addr: strings.TrimPrefix(server.URL, "http://")}
	data := []byte(`{"action":"activate","window":"42","pid":5}`)
	_, err := rt.Call(ctx, "mcp", "gui_act", data)
	if err == nil || err.Error() != "ERR_OUTCOME_UNKNOWN" || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
	_, err = rt.Call(ctx, "mcp", "gui_act", data)
	if err == nil || err.Error() != "ERR_CANCELLED" || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
}
