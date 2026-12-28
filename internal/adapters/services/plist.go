package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dokix2/dk/internal/service"
)

func (a Adapter) logPath(r service.Record) string {
	return filepath.Join(a.paths.Home, "Library", "Logs", "dk", r.Name+".log")
}

func (a Adapter) plist(r service.Record) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>`)
	fmt.Fprintf(&b, "<!-- dk %s -->", r.Generation)
	str := func(s string) {
		b.WriteString("<string>")
		_ = xml.EscapeText(&b, []byte(s))
		b.WriteString("</string>")
	}
	b.WriteString("<key>Label</key>")
	str(r.Label)
	b.WriteString("<key>ProgramArguments</key><array>")
	for _, arg := range r.Argv {
		str(arg)
	}
	b.WriteString("</array><key>WorkingDirectory</key>")
	str(r.Cwd)
	b.WriteString("<key>StandardOutPath</key>")
	str(a.logPath(r))
	b.WriteString("<key>StandardErrorPath</key>")
	str(a.logPath(r))
	b.WriteString("<key>RunAtLoad</key><true/><key>KeepAlive</key>")
	if r.Restart == "always" {
		b.WriteString("<true/>")
	} else {
		b.WriteString("<dict><key>SuccessfulExit</key><false/></dict>")
	}
	b.WriteString("<key>ThrottleInterval</key><integer>10</integer></dict></plist>\n")
	return b.Bytes()
}

// Parse only the subset that describes one supervised foreground program.
// Keep the source intact. Never translate an unknown trigger into a service
// or include an agent's environment or raw XML in discovery and errors.
type node struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
	Items   []node `xml:",any"`
}

func (n node) is(kind string) bool {
	return n.XMLName.Space == "" && n.XMLName.Local == kind
}

func (n node) scalar(kind string) bool { return n.is(kind) && len(n.Items) == 0 }
func (n node) flag(kind string) bool   { return n.scalar(kind) && strings.TrimSpace(n.Text) == "" }

func (n node) dict() map[string]node {
	if !n.is("dict") || strings.TrimSpace(n.Text) != "" || len(n.Items)%2 != 0 {
		return nil
	}
	fields := map[string]node{}
	for i := 0; i < len(n.Items); i += 2 {
		k := n.Items[i]
		if !k.scalar("key") || k.Text == "" {
			return nil
		}
		if _, dup := fields[k.Text]; dup {
			return nil
		}
		fields[k.Text] = n.Items[i+1]
	}
	return fields
}

type agent struct {
	label string
	spec  service.Spec
	logs  []string
}

func (a Adapter) parse(raw []byte, label string) (agent, error) {
	var empty agent
	var doc node
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&doc) != nil || !doc.is("plist") || len(doc.Items) != 1 || strings.TrimSpace(doc.Text) != "" {
		return empty, service.ErrUnsupported
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if space, ok := token.(xml.CharData); err != nil || !ok || len(bytes.TrimSpace(space)) != 0 {
			return empty, service.ErrUnsupported
		}
	}
	fields := doc.Items[0].dict()
	if !fields["Label"].scalar("string") {
		return empty, service.ErrUnsupported
	}
	result := agent{label: fields["Label"].Text, spec: service.Spec{Name: "candidate", Cwd: "/"}}
	cmd := &result.spec
	if argv, ok := fields["ProgramArguments"]; ok {
		if !argv.is("array") || strings.TrimSpace(argv.Text) != "" || len(argv.Items) == 0 {
			return empty, service.ErrUnsupported
		}
		for _, item := range argv.Items {
			if !item.scalar("string") {
				return empty, service.ErrUnsupported
			}
			cmd.Argv = append(cmd.Argv, item.Text)
		}
	}
	if program, ok := fields["Program"]; ok {
		if !program.scalar("string") || len(cmd.Argv) > 0 && cmd.Argv[0] != program.Text {
			return empty, service.ErrUnsupported
		}
		if len(cmd.Argv) == 0 {
			cmd.Argv = []string{program.Text}
		}
	}
	if cwd, ok := fields["WorkingDirectory"]; ok {
		if !cwd.scalar("string") {
			return empty, service.ErrUnsupported
		}
		cmd.Cwd = cwd.Text
	}
	keep := fields["KeepAlive"]
	if keep.flag("true") {
		cmd.Restart = "always"
	} else if props := keep.dict(); len(props) == 1 && props["SuccessfulExit"].flag("false") {
		cmd.Restart = "on-failure"
	}
	// A known command or label can reveal a collision even when another
	// property (for example, a timer) prevents adoption. Never execute
	// this partial result or include its arguments in discovery output.
	if result.label != label || !cmd.Valid() {
		return result, service.ErrUnsupported
	}
	for _, key := range []string{"StandardOutPath", "StandardErrorPath"} {
		v, ok := fields[key]
		if !ok {
			continue
		}
		base := filepath.Join(a.paths.Home, "Library", "Logs")
		rel, err := filepath.Rel(base, v.Text)
		if !v.scalar("string") || !service.Absolute(v.Text) || err != nil || !filepath.IsLocal(rel) || rel == "." {
			return result, service.ErrUnsupported
		}
		if !slices.Contains(result.logs, v.Text) {
			result.logs = append(result.logs, v.Text)
		}
	}
	for key, v := range fields {
		switch key {
		case "Label", "Program", "ProgramArguments", "WorkingDirectory", "KeepAlive", "StandardOutPath", "StandardErrorPath":
		case "RunAtLoad":
			if !v.flag("true") {
				return result, service.ErrUnsupported
			}
		case "EnvironmentVariables":
			env := v.dict()
			if env == nil {
				return result, service.ErrUnsupported
			}
			for k, val := range env {
				if !val.scalar("string") || !service.ValidText(k) || strings.Contains(k, "=") {
					return result, service.ErrUnsupported
				}
			}
		case "ProcessType":
			if !v.scalar("string") || !slices.Contains([]string{"Background", "Standard", "Interactive", "Adaptive"}, v.Text) {
				return result, service.ErrUnsupported
			}
		case "ThrottleInterval", "Umask":
			if _, err := strconv.ParseUint(v.Text, 10, 32); err != nil || !v.scalar("integer") {
				return result, service.ErrUnsupported
			}
		default:
			return result, service.ErrUnsupported
		}
	}
	return result, nil
}

func (a Adapter) Import(name, label string) (service.Record, error) {
	if a.system != "darwin" || !service.ImportLabel(label) {
		return service.Record{}, service.ErrUnsupported
	}
	r := service.Record{Label: label}
	_, src := a.files(r)
	src.imported = true
	raw, e := src.read()
	if e != nil || raw == nil {
		return service.Record{}, service.ErrConflict
	}
	entry, e := a.parse(raw, label)
	if e != nil {
		return service.Record{}, e
	}
	r.Spec = entry.spec
	r.Name = name
	r.Original = fmt.Sprintf("%x", sha256.Sum256(raw))
	if !r.Valid() {
		return service.Record{}, service.ErrInvalid
	}
	return r, nil
}

func (a Adapter) scan(ctx context.Context, includeOwned bool, visit func(service.Candidate, agent) error) error {
	if a.system != "darwin" {
		return service.ErrUnsupported
	}
	_, source := a.files(service.Record{})
	dir, err := source.parent(false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return service.ErrConflict
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return service.ErrOS
	}
	slices.Sort(names)
	for _, name := range names {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		label, ok := strings.CutSuffix(name, ".plist")
		if !ok || (!service.ImportLabel(label) && !(includeOwned && strings.HasPrefix(label, service.Prefix))) {
			continue
		}
		_, src := a.files(service.Record{Label: label})
		src.imported = true
		item := service.Candidate{Label: label, File: src.path, State: "available"}
		var entry agent
		if raw, err := src.readAt(int(dir.Fd()), name); err != nil || raw == nil {
			item.State = "unsafe"
		} else if entry, err = a.parse(raw, label); err != nil {
			item.State = "unsupported"
		}
		if err := visit(item, entry); err != nil {
			return err
		}
	}
	return nil
}

func (a Adapter) Discover(ctx context.Context) ([]service.Candidate, error) {
	items := []service.Candidate{}
	err := a.scan(ctx, false, func(item service.Candidate, _ agent) error { items = append(items, item); return nil })
	return items, err
}

func (a Adapter) CheckDuplicate(ctx context.Context, r service.Record) error {
	if r.Generation == "" && !r.Imported() {
		private, login := a.files(r)
		for _, f := range []file{private, login} {
			if raw, e := f.read(); e != nil || raw != nil {
				return service.ErrConflict
			}
		}
	}
	if a.system == "linux" {
		return nil
	}
	return a.scan(ctx, true, func(item service.Candidate, entry agent) error {
		if item.Label != r.Label && (strings.EqualFold(entry.label, r.Label) || service.SameCommand(entry.spec, r.Spec)) {
			return service.ErrConflict
		}
		return nil
	})
}
