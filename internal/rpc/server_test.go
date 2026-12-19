package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type handler func(context.Context, string, json.RawMessage) (any, *Error)

func (h handler) Call(ctx context.Context, name string, p json.RawMessage) (any, *Error) {
	return h(ctx, name, p)
}

func TestOneShotCancellationAfterDispatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h := handler(func(context.Context, string, json.RawMessage) (any, *Error) {
		cancel()
		return nil, &Error{Code: -32001, Message: "Canceled"}
	})
	if err := RunMessage(ctx, h, []byte(`{"jsonrpc":"2.0","id":1,"method":"test"}`), io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestFramingAndBatch(t *testing.T) {
	var called []string
	h := handler(func(_ context.Context, name string, _ json.RawMessage) (any, *Error) {
		called = append(called, name)
		if name == "unavailable" {
			return "private", &Error{Code: -32000, Message: "Unavailable"}
		}
		return name, nil
	})
	var out bytes.Buffer
	input := strings.Join([]string{
		`[{"jsonrpc":"2.0","id":12,"method":"first"},{"jsonrpc":"2.0","method":"ignored"},42,{"jsonrpc":"2.0","method":"unavailable","id":"x"}]`,
		`[{"jsonrpc":"2.0","method":"ignored"}]`,
		`[]`,
		`{}{}`,
		`{"jsonrpc":"2.0","id":"end","method":"last"}`,
	}, "\n")
	if err := Serve(t.Context(), h, strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	if strings.Join(called, ",") != "first,unavailable,last" || strings.Contains(out.String(), "private") {
		t.Fatal(called, out.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var batch []reply
	if len(lines) != 4 || json.Unmarshal([]byte(lines[0]), &batch) != nil || len(batch) != 3 || string(batch[0].ID) != "12" || batch[1].Error.Code != -32600 || string(batch[1].ID) != "null" || batch[2].Error.Code != -32000 {
		t.Fatal(out.String())
	}
	for i, code := range []int{-32600, -32700, 0} {
		var r reply
		if err := json.Unmarshal([]byte(lines[i+1]), &r); err != nil {
			t.Fatal(err)
		}
		if code != 0 && (r.Error == nil || r.Error.Code != code) || code == 0 && (r.Error != nil || r.Result != "last") {
			t.Fatal(r)
		}
	}
}

func TestBatchWritesBeforeNextDispatch(t *testing.T) {
	const batch = `[{"jsonrpc":"2.0","method":"get","id":1},{"jsonrpc":"2.0","method":"get","id":2}]`
	var out bytes.Buffer
	var calls int
	h := handler(func(context.Context, string, json.RawMessage) (any, *Error) {
		calls++
		if calls == 2 && !strings.Contains(out.String(), `"result":1`) {
			t.Fatal("previous result is still buffered")
		}
		return calls, nil
	})
	if err := RunMessage(t.Context(), h, []byte(batch), &out); err != nil || calls != 2 ||
		!json.Valid(out.Bytes()) || strings.Count(out.String(), "\n") != 1 {
		t.Fatal(calls, out.String(), err)
	}
	calls = 0
	r, w := io.Pipe()
	r.Close()
	defer w.Close()
	if err := RunMessage(t.Context(), h, []byte(batch), w); !errors.Is(err, io.ErrClosedPipe) || calls != 1 {
		t.Fatal("dispatched after a broken pipe", calls, err)
	}
}

func TestRejectAmbiguousOrExcessiveInput(t *testing.T) {
	h := handler(func(context.Context, string, json.RawMessage) (any, *Error) {
		t.Fatal("invalid request was dispatched")
		return nil, nil
	})
	const start = `{"jsonrpc":"2.0","method":"write",`
	const good = start + `"id":"one"}`
	for _, s := range []string{
		start + `"id":1,"i\u0064":2}`,
		start + `"id":1,"params":{"x":{"a":1,"a":2}}}`,
		start + `"id":null}`, start + `"id":2.5}`, start + `"id":true}`,
		start + `"id":1,"params":{"APPROVED":true}}`,
		start + `"id":1,"params":{"items":[],"item\u017f":[]}}`,
		start + `"id":1,"params":{"items":null}}`,
		start + `"id":2,"extra":false}`,
		start + `"id":3,"params":` + strings.Repeat("[", 14) + "0" + strings.Repeat("]", 14) + "}",
		"[" + strings.Repeat(good+",", 32) + good + "]",
		good + strings.Repeat("!", maxMessage),
		string([]byte{0xff}),
	} {
		var out bytes.Buffer
		if err := RunMessage(t.Context(), h, []byte(s), &out); err != nil {
			t.Fatal(err)
		}
		var r reply
		if json.Unmarshal(out.Bytes(), &r) != nil || r.Error == nil || r.Error.Code != -32600 && r.Error.Code != -32700 {
			t.Fatal(out.String())
		}
	}
	if err := Serve(t.Context(), h, strings.NewReader(strings.Repeat("a", maxMessage+2)), io.Discard); err == nil {
		t.Fatal("unbounded line accepted")
	}
}

func TestCancelIdleSessionAndBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	in, w := io.Pipe()
	defer in.Close()
	defer w.Close()
	done := make(chan error, 1)
	seen := make(chan struct{})
	h := handler(func(context.Context, string, json.RawMessage) (any, *Error) {
		close(seen)
		return true, nil
	})
	go func() { done <- Serve(ctx, h, in, io.Discard) }()
	const msg = `{"jsonrpc":"2.0","method":"hello","id":1}`
	if _, err := io.WriteString(w, msg+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-seen:
	case <-time.After(3 * time.Second):
		t.Fatal("did not handle frame before EOF")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("idle session did not exit")
	}
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	h = handler(func(context.Context, string, json.RawMessage) (any, *Error) {
		calls++
		cancel()
		return true, nil
	})
	if err := RunMessage(ctx, h, []byte("["+msg+","+msg+"]"), io.Discard); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
}
