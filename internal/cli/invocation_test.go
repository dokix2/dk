package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/marketplace"
	"github.com/dokix2/dk/internal/pluginspec"
)

func TestCommandInvocationBounds(t *testing.T) {
	bin := os.Getenv("DK_TEST_DK")
	if !filepath.IsAbs(bin) {
		t.Skip("set DK_TEST_DK to an isolated test build")
	}
	s := newSandbox(t)
	dir := filepath.Join(s.home, "calls")
	index := marketplace.Index{Schema: 2, Name: "Call graph"}
	optional := sibling("decorator")
	optional.Optional = true
	add := func(id, body string, req ...pluginspec.Requirement) {
		file := id + "-1.0.0"
		script := "#!/bin/sh\nset -eu\n" + body + "\n"
		p := pluginWith(id, "1.0.0", req...)
		artifact := p.Platforms[environment.Platform]
		artifact.SHA256 = marketplace.Digest([]byte(script))
		p.Platforms[environment.Platform] = artifact
		s.write(filepath.Join(dir, file), script)
		index.Plugins = append(index.Plugins, p)
	}
	// Every test command is bounded even if a future change breaks the guard.
	add("entry", `case "$1" in
 direct) exec "$DK_EXECUTABLE" entry done ;;
 indirect) exec "$DK_EXECUTABLE" middle back ;;
 sibling) "$DK_EXECUTABLE" middle done; exec "$DK_EXECUTABLE" middle done ;;
 transitive) exec "$DK_EXECUTABLE" leaf done ;;
 nested) exec "$DK_EXECUTABLE" middle next ;;
 optional) exec "$DK_EXECUTABLE" decorator done ;;
 write) exec "$DK_EXECUTABLE" plugin remove leaf --yes ;;
 batch) exec "$DK_EXECUTABLE" connect --request '[{"id":1,"jsonrpc":"2.0","method":"plugin.why","params":{"name":"leaf"}},{"id":2,"jsonrpc":"2.0","method":"plugin.update","params":{"name":"entry"}},{"id":3,"jsonrpc":"2.0","method":"plugin.run","params":{"name":"leaf"}},{"id":4,"jsonrpc":"2.0","method":"hello"}]' ;;
 *) echo unintended ;;
 esac`, sibling("middle"), optional)
	add("middle", `case "$1" in
 back) exec "$DK_EXECUTABLE" entry done ;;
 next) exec "$DK_EXECUTABLE" leaf done ;;
 *) echo middle ;;
 esac`, sibling("leaf"))
	add("leaf", "echo leaf")
	add("decorator", "echo decorator")
	s.write(filepath.Join(dir, "marketplace.json"), s.json(index))
	s.run("marketplace", "add", "demo", dir, "--yes")
	s.run("plugin", "install", "demo/entry", "--yes")
	s.run("plugin", "install", "demo/decorator", "--yes")
	run := func(op string, success bool) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, "entry", op)
		cmd.Dir = s.home
		cmd.Env = []string{"HOME=" + s.home, "PATH=/usr/bin:/bin", "TMPDIR=" + s.home}
		b, e := cmd.CombinedOutput()
		if ctx.Err() != nil || (e == nil) != success {
			t.Fatalf("operation %q %v %s", op, e, b)
		}
		return string(b)
	}
	for op, reason := range map[string]string{"direct": "call_cycle", "indirect": "entry -> middle -> entry", "transitive": "undeclared_dependency", "optional": "undeclared_dependency", "write": "plugin_call_denied"} {
		if v := run(op, false); !strings.Contains(v, reason) || strings.Contains(v, "unintended") {
			t.Fatal(op, v)
		}
	}
	if run("sibling", true) != "middle\nmiddle\n" || run("nested", true) != "leaf\n" {
		t.Fatal("non-cyclic reuse rejected")
	}
	var batch []struct {
		Result json.RawMessage
		Error  struct{ Data string }
	}
	if err := json.Unmarshal([]byte(run("batch", true)), &batch); err != nil || len(batch) != 4 || len(batch[0].Result) == 0 || len(batch[3].Result) == 0 || batch[1].Error.Data != "plugin_call_denied" || batch[2].Error.Data != "plugin_call_denied" {
		t.Fatal(err, batch)
	}
	s.run("plugin", "install", "demo/entry", "--optional", "decorator", "--yes")
	if run("optional", true) != "decorator\n" {
		t.Fatal("optional declaration was not applied")
	}
}
