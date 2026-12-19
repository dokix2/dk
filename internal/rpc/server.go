// Package rpc serves JSON-RPC 2.0 messages on a caller-owned pair of streams.
// A session is a single process. Calls run in order and never share stdin or
// stdout with a child installer. No listener, daemon or per-user socket.
package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"unicode/utf8"
)

const maxMessage = 1 << 20

var fieldName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Kind    string `json:"data,omitempty"`
}
type Handler interface {
	Call(context.Context, string, json.RawMessage) (any, *Error)
}

type reply struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

func failure(code int, message string) reply {
	return reply{Version: "2.0", Error: &Error{Code: code, Message: message}}
}

// Detect duplicates (including escaped aliases) before decoding. The
// supported envelopes and named parameters use case-sensitive lower-case keys.
func unique(d *json.Decoder, depth int) bool {
	if depth > 12 {
		return false
	}
	token, err := d.Token()
	if err != nil || token == nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			key, e := d.Token()
			k, ok := key.(string)
			if e != nil || !ok || !fieldName.MatchString(k) || seen[k] || !unique(d, depth+1) {
				return false
			}
			seen[k] = true
		}
	case json.Delim('['):
		for d.More() {
			if !unique(d, depth+1) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}

func Decode(data json.RawMessage, dst any) bool {
	if len(data) == 0 {
		data = json.RawMessage("{}")
	}
	if data[0] != '{' {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(dst) == nil && dec.Decode(new(any)) == io.EOF
}

func validID(id json.RawMessage) bool {
	if len(id) == 0 || id[0] == '"' {
		return true
	}
	_, err := strconv.ParseInt(string(id), 10, 64)
	return err == nil
}

func request(ctx context.Context, h Handler, raw json.RawMessage) *reply {
	bad := failure(-32600, "Invalid Request")
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var req struct {
		Version string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if !unique(d, 0) || !Decode(raw, &req) || req.Version != "2.0" || req.Method == "" || !validID(req.ID) {
		return &bad
	}
	// There are no fire-and-forget operations on this interface. A missing
	// response must never be mistaken for permission to change a machine.
	if len(req.ID) == 0 {
		return nil
	}
	r := &reply{Version: "2.0", ID: req.ID}
	r.Result, r.Error = h.Call(ctx, req.Method, req.Params)
	if r.Error != nil {
		r.Result = nil
	} else if r.Result == nil {
		r.Result = json.RawMessage("null")
	}
	return r
}

func RunMessage(ctx context.Context, h Handler, raw []byte, out io.Writer) error {
	_, out, release, err := WatchStreams(ctx, nil, out)
	if err != nil {
		return err
	}
	defer release()
	if err := runMessage(ctx, h, raw, out); err != nil {
		return err
	}
	// Regular files and /dev/null do not use the cancellable pipe writer.
	// A one-shot request interrupted in its handler must still exit canceled.
	return ctx.Err()
}

func runMessage(ctx context.Context, h Handler, raw []byte, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	if len(raw) > maxMessage || !utf8.Valid(raw) || !json.Valid(raw) {
		return enc.Encode(failure(-32700, "Parse error"))
	}
	raw = bytes.TrimSpace(raw)
	if raw[0] == '[' {
		var batch []json.RawMessage
		if json.Unmarshal(raw, &batch) != nil || len(batch) == 0 || len(batch) > 32 {
			return enc.Encode(failure(-32600, "Invalid Request"))
		}
		// A command can return tens of MiB. Keep one response at a time and
		// stop dispatching on a broken connection. The batch is still a
		// single JSON array followed by a newline. Ignore notification-only
		// batches without emitting an empty array.
		prefix := "["
		for _, req := range batch {
			if err := ctx.Err(); err != nil {
				return err
			}
			if r := request(ctx, h, req); r != nil {
				b, err := json.Marshal(r)
				if err != nil {
					return err
				}
				if _, err := io.WriteString(out, prefix); err != nil {
					return err
				}
				if _, err := out.Write(b); err != nil {
					return err
				}
				prefix = ","
			}
		}
		if prefix == "," {
			_, err := io.WriteString(out, "]\n")
			return err
		}
	} else if r := request(ctx, h, raw); r != nil {
		return enc.Encode(r)
	}
	return nil
}

// Serve accepts one compact message per line. EOF finishes the last complete
// call. Cancel can also release a process waiting for its next request.
func Serve(ctx context.Context, h Handler, in io.Reader, out io.Writer) error {
	in, out, release, err := WatchStreams(ctx, in, out)
	if err != nil {
		return err
	}
	defer release()
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 8192), maxMessage+1)
	for s.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := runMessage(ctx, h, s.Bytes(), out); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if s.Err() != nil {
		return errors.New("could not read bounded RPC input")
	}
	return nil
}
