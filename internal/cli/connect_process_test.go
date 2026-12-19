package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dokix2/dk/internal/environment"
)

// os.Stdin inherited across exec can behave differently from an io.Pipe.
// Keep both ends open while sending a signal, including under backpressure.
func TestConnectProcessExit(t *testing.T) {
	bin := os.Getenv("DK_TEST_DK")
	if bin == "" {
		t.Skip("set DK_TEST_DK to a local test build")
	}
	for _, mode := range []string{"eof", "idle", "partial", "backpressure"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "connect")
			cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			const hello = `{"jsonrpc":"2.0","id":1,"method":"hello"}`
			reader := bufio.NewReader(out)
			for i := 0; i < 20; i++ {
				if _, err = io.WriteString(in, hello+"\n"); err != nil {
					t.Fatal(err)
				}
				line, err := reader.ReadBytes('\n')
				if err != nil || !json.Valid(line) {
					t.Fatal(string(line), err)
				}
			}
			sig := os.Signal(syscall.SIGTERM)
			switch mode {
			case "eof":
				if err = in.Close(); err != nil {
					t.Fatal(err)
				}
			case "partial":
				sig = os.Interrupt
				if _, err = io.WriteString(in, `{"jsonrpc":`); err != nil {
					t.Fatal(err)
				}
			case "backpressure":
				// A response far larger than a typical pipe buffer.
				frame := strings.Replace(hello, `"id":1`, `"id":"`+strings.Repeat("x", 8192)+`"`, 1)
				if _, err = io.WriteString(in, "["+strings.Repeat(frame+",", 31)+frame+"]\n"); err != nil {
					t.Fatal(err)
				}
				if _, err = reader.Peek(1); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "eof" {
				if err = cmd.Process.Signal(sig); err != nil {
					t.Fatal(err)
				}
			}
			err = cmd.Wait()
			var exit *exec.ExitError
			if ctx.Err() != nil || mode == "eof" && err != nil || mode != "eof" && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
				t.Fatal(mode, err, ctx.Err())
			}
		})
	}
}

func TestRPCSelfInstallInTemporaryHome(t *testing.T) {
	current, previous := os.Getenv("DK_TEST_DK"), os.Getenv("DK_TEST_PREVIOUS")
	if !filepath.IsAbs(current) || !filepath.IsAbs(previous) {
		t.Skip("set both test binaries")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(home, ".local/bin/dk")
	run := func(bin string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Env = []string{"HOME=" + home, "PATH=" + filepath.Dir(dst) + ":/usr/bin:/bin"}
		cmd.Dir = home
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(data))
		}
		return data
	}
	preview := func() environment.SelfReport {
		t.Helper()
		var cli environment.SelfReport
		var rpc struct{ Result environment.SelfReport }
		a := run(current, "core", "install-self", "--json")
		b := run(current, "connect", "--request", `{"jsonrpc":"2.0","id":1,"method":"core.install_self"}`)
		if json.Unmarshal(a, &cli) != nil || json.Unmarshal(b, &rpc) != nil || cli != rpc.Result || cli.Path != dst || len(cli.PlanID) != 64 {
			t.Fatal(string(a), string(b))
		}
		return cli
	}
	initial := preview()
	if initial.Action != "install" {
		t.Fatal(initial)
	}
	run(previous, "core", "install-self", "--yes")
	next := preview()
	if next.Action != "replace" || next.PlanID == initial.PlanID {
		t.Fatal(next)
	}
	request := func(id string) rpcReply {
		t.Helper()
		var reply rpcReply
		msg := `{"jsonrpc":"2.0","id":2,"method":"core.install_self","params":{"approved":true,"plan_id":"` + id + `"}}`
		raw := run(current, "connect", "--request", msg)
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatal(err, string(raw))
		}
		return reply
	}
	if r := request(initial.PlanID); r.Error == nil || r.Error.Kind != "plan_changed" || preview() != next {
		t.Fatal("wrong approval accepted", r)
	}
	if r := request(next.PlanID); r.Error != nil {
		t.Fatal(r.Error)
	}
	final := preview()
	if final.Action != "noop" || final.State != "ok" || final.Current != initial.Target {
		t.Fatal(final)
	}
	before, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if r := request(final.PlanID); r.Error != nil {
		t.Fatal(r.Error)
	}
	after, err := os.Stat(dst)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("repeated approval rewrote dk", err)
	}
}
