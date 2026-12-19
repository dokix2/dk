// A tiny command-v1 provider for isolated host tests. Faults deliberately
// violate the wire contract so the tests can check the host's failure modes.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	wire "github.com/dokix2/dk/protocol/commandv1"
)

func main() {
	dir := os.Getenv("HOME")
	file := func(s string) string { return filepath.Join(dir, s) }
	if !filepath.IsAbs(dir) || dir == "/" || os.Getenv("DK_CALL_PATH") != "notes" || !filepath.IsAbs(os.Getenv("DK_EXECUTABLE")) {
		os.Exit(98)
	}
	if len(os.Args) != 2 || os.Args[1] != wire.Argument {
		fmt.Println("ordinary command")
		return
	}
	var req wire.Request
	raw, err := io.ReadAll(os.Stdin)
	if err != nil || json.Unmarshal(raw, &req) != nil || req.Name != "notes" || req.Schema != 1 {
		os.Exit(97)
	}
	fmt.Fprintln(os.Stderr, "private-test-diagnostic")
	mode, _ := os.ReadFile(file("fault"))
	if string(mode) == "malformed" {
		fmt.Println("private-test-invalid")
		return
	}
	previous, _ := os.ReadFile(file("value"))
	review, _ := json.Marshal(map[string]string{"before": string(previous)})
	reply := wire.Response{Schema: 1, Name: req.Name, Action: req.Action, Stage: req.Stage, State: "ok", Data: review}
	switch req.Stage {
	case wire.Read:
		if req.Action != "status" || req.Review != nil {
			os.Exit(91)
		}
	case wire.Plan:
		if req.Action != "save" || req.Review != nil {
			os.Exit(92)
		}
	case wire.Apply:
		if req.Action != "save" || !bytes.Equal(req.Review, review) {
			os.Exit(93)
		}
		var in struct{ Value string }
		if json.Unmarshal(req.Input, &in) != nil || os.WriteFile(file("value"), []byte(in.Value), 0600) != nil {
			os.Exit(94)
		}
		if string(mode) == "lost" {
			os.Exit(1)
		}
		reply.Data = req.Input
	default:
		os.Exit(95)
	}
	if err := json.NewEncoder(os.Stdout).Encode(reply); err != nil {
		os.Exit(96)
	}
}
