package commands

import (
	"encoding/json"
	"strings"
	"testing"

	wire "github.com/dokix2/dk/protocol/commandv1"
)

func TestCommandInput(t *testing.T) {
	in := Call{Name: "counter", Action: "count.add", Input: json.RawMessage(` {"z":18446744073709551615,"a":[{"n":true}]} `)}
	got, err := in.Normalize()
	if err != nil || string(got.Input) != `{"a":[{"n":true}],"z":18446744073709551615}` {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"[]", "null", "true", "{}{}", "{}", `{"n":null}`, `{"N":1}`, `{"n":1,"n":3}`, `{"a":[{"b":true,"\u0062":2}]}`,
		`{"a-b":3}`, `{"a":` + strings.Repeat("[", 12) + "1" + strings.Repeat("]", 12) + "}", strings.Repeat(" ", wire.InputLimit+1), "{\"a\":\"\xff\"}"} {
		in.Input = []byte(bad)
		if bad == "{}" {
			in.Name = "connect"
		} else {
			in.Name = "counter"
		}
		if _, err := in.Normalize(); err != ErrInvalid {
			t.Fatalf("accepted input of size %d", len(bad))
		}
	}
	if call, err := (Call{Name: "counter", Action: "value"}).Normalize(); err != nil || string(call.Input) != "{}" {
		t.Fatal(call, err)
	}
}

func TestCommandResponseContract(t *testing.T) {
	req := wire.Request{Schema: 1, Name: "counter", Action: "echo", Stage: "read"}
	const good = `{"schema":1,"name":"counter","action":"echo","stage":"read","state":"ok","data":{"Mixed":null},"error":null}`
	const partial = `{"schema":1,"name":"counter","action":"echo","stage":"read","state":"partial","data":{"id":"11"},"error":{"code":"io_error","message":"Stopped."}}`
	for _, tc := range []struct {
		data string
		code int
	}{{good, 0}, {partial, 1}, {partial, 3}, {strings.Replace(partial, "partial", "failed", 1), 2}} {
		if r, err := Decode(req, []byte(tc.data), tc.code); err != nil || r.ExitCode != tc.code {
			t.Fatal(r, err)
		}
	}
	for _, pair := range [][2]string{{"1", "2"}, {"counter", "other"}, {"echo", "status"}, {"\"read\"", "\"apply\""}, {"ok", "unknown"},
		{`"name"`, `"Name"`}, {`"action"`, `"action":"status","action"`}, {`"Mixed"`, `"Mixed":0,"Mixed"`},
		{`{"Mixed":null}`, "null"}, {`{"Mixed":null}`, "[]"}, {`,"error":null`, ""}, {`"error":null`, `"error":{}`}, {`"error":null`, `"error":null,"exit_code":0`}} {
		b := strings.Replace(good, pair[0], pair[1], 1)
		if _, err := Decode(req, []byte(b), 0); err != ErrContract {
			t.Fatal(b)
		}
	}
	for _, tc := range []struct {
		body string
		code int
	}{
		{good, 1}, {good + good, 0}, {"", 1}, {partial, 0}, {partial, 4}, {partial, 137},
		{strings.Replace(partial, "io_error", "bad code", 1), 1}, {strings.Replace(partial, "Stopped.", `oops\n`, 1), 1},
		{strings.Replace(partial, `"code"`, `"Code"`, 1), 1}, {strings.Replace(partial, `"code"`, `"secret":"no","code"`, 1), 1},
		{strings.Replace(partial, `"code"`, `"cause":"","code"`, 1), 1},
		{strings.Replace(partial, `"code"`, `"http_status":0,"code"`, 1), 1},
		{strings.Replace(partial, `"code"`, `"retry_after_seconds":null,"code"`, 1), 1},
		{strings.Replace(partial, `{"id":"11"}`, "null", 1), 1},
	} {
		if _, err := Decode(req, []byte(tc.body), tc.code); err != ErrContract {
			t.Fatal(tc)
		}
	}
	req.Stage = wire.Plan
	plan := strings.Replace(good, `"read"`, `"plan"`, 1)
	if _, err := Decode(req, []byte(strings.Replace(plan, `"Mixed"`, `"`+strings.Repeat("x", wire.ReviewLimit)+`"`, 1)), 0); err != ErrContract {
		t.Fatal(err)
	}
	if _, err := Decode(req, []byte(strings.Replace(partial, `"read"`, `"plan"`, 1)), 1); err != ErrContract {
		t.Fatal(err)
	}
}
