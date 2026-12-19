// An independent non-agent resource manager for host contract tests. One
// chart/summary is rendered into either a light or dark local file.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	cmd "github.com/dokix2/dk/protocol/commandv1"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

func sum(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func main() {
	if len(os.Args) == 2 && os.Args[1] == cmd.Argument {
		var q cmd.Request
		if os.Getenv("DK_CALL_PATH") != "charts" || os.Getenv("DK_EXECUTABLE") == "" ||
			json.NewDecoder(os.Stdin).Decode(&q) != nil || q.Name != "charts" || q.Action != "explain" || q.Stage != cmd.Read {
			os.Exit(18)
		}
		json.NewEncoder(os.Stdout).Encode(cmd.Response{Schema: cmd.Version, Name: q.Name, Action: q.Action,
			Stage: q.Stage, State: "ok", Data: json.RawMessage(`{"topic":"charts"}`)})
		return
	}
	if os.Getenv("DK_CALL_PATH") != "@manager" || os.Getenv("DK_EXECUTABLE") != "" || os.Getenv("SAMPLE_PRIVATE_TOKEN") != "" || len(os.Args) != 4 {
		os.Exit(19)
	}
	var q wire.Request
	if json.NewDecoder(os.Stdin).Decode(&q) != nil || q.Manager != "charts" || q.Op != os.Args[3] {
		os.Exit(20)
	}
	r := q.Reply()
	root := os.Getenv("HOME")
	flag, _ := os.ReadFile(filepath.Join(root, "fault"))
	mode := string(flag)
	var in struct {
		Version string        `json:"version"`
		Plugins []wire.Plugin `json:"plugins"`
		Tools   []wire.Tool   `json:"tools"`
		Launch  *wire.Launch  `json:"launch"`
		Note    string        `json:"note"`
	}
	data, _ := os.ReadFile(filepath.Join(q.Root, "chart.json"))
	if q.Root != "" && json.Unmarshal(data, &in) != nil {
		r.Error = "chart_missing"
		json.NewEncoder(os.Stdout).Encode(r)
		return
	}
	item := "chart/summary"
	link := q.Desired
	if link == nil {
		link = q.Previous
	}
	file := ""
	if link != nil {
		file = filepath.Join(root, "view-"+link.Target)
	}
	switch q.Op {
	case "describe":
		if len(q.Choices) == 0 {
			r.Offers = []wire.Offer{{Item: item, Version: in.Version, Content: sum(data), Targets: []string{"light", "dark"}}}
		}
		for _, c := range q.Choices {
			if c.Item != item || c.Target != "light" && c.Target != "dark" {
				r.Error = "unsupported_target"
				break
			}
			m := wire.Definition{Schema: 1, Manager: q.Manager, Key: "opaque." + c.Target, State: "enabled", Version: in.Version, Content: sum(data), Plugins: in.Plugins, Tools: in.Tools, Enabled: c.Enabled, Launch: in.Launch, Payload: json.RawMessage(`{"layout":"simple"}`)}
			d := wire.Description{Item: c.Item, Target: c.Target, Definition: m}
			switch mode {
			case "wrong_target":
				d.Target = "other"
			case "bad_manager":
				d.Definition.Manager = "wrong"
			case "bad_key":
				d.Definition.Key = "moved"
			case "bad_options":
				d.Definition.Enabled = []string{"extra"}
			case "empty":
				continue
			case "duplicate":
				r.Descriptions = append(r.Descriptions, d)
			case "extra":
				r.Observation = &wire.Observation{Location: strings.Repeat("b", 64)}
			case "state":
				d.Definition.State = "disabled"
			}
			r.Descriptions = append(r.Descriptions, d)
		}
	case "inspect":
		o := &wire.Observation{Location: sum([]byte(file))}
		if mode == "alias" {
			o.Location = sum([]byte("same"))
		}
		if b, e := os.ReadFile(file); e == nil {
			o.Actual = sum(b)
		}
		if q.Desired != nil {
			o.Expected = sum([]byte(q.Desired.Definition.Content))
		}
		if mode == "cannot_inspect" && q.Change != "" {
			r.Error = "temporary"
			break
		}
		r.Observation = o
	case "prepare":
		r.Prepared = sum([]byte(q.Change))
	case "activate", "detach":
		if q.Prepared != sum([]byte(q.Change)) {
			os.Exit(22)
		}
		if mode == "before" {
			os.Exit(23)
		}
		if q.Desired == nil {
			os.Remove(file)
		} else if os.WriteFile(file, []byte(q.Desired.Definition.Content), 0600) != nil {
			os.Exit(24)
		}
		if mode == "after" {
			os.Exit(25)
		}
		if mode == "lost" {
			os.WriteFile(filepath.Join(root, "fault"), []byte("cannot_inspect"), 0600)
			os.Exit(26)
		}
		if mode == "wrong_write" {
			os.WriteFile(file, []byte("manual"), 0600)
		}
	default:
		os.Exit(21)
	}
	if mode == "reply_id" {
		r.Manager = "other"
	}
	if mode == "duplicate_field" {
		fmt.Print(`{"schema":1,"schema":1}`)
		return
	}
	json.NewEncoder(os.Stdout).Encode(r)
}
