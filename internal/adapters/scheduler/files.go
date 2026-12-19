package scheduler

import (
	"bytes"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dokix2/dk/internal/schedule"
)

// Parse just the top-level keys used by launchd. EnvironmentVariables and
// other dictionaries can contain arbitrary values and are never reported.
func readAgent(reg *schedule.Registration, dir string) []string {
	reg.File = filepath.Join(dir, reg.Label+".plist")
	raw, e := readFile(reg.File)
	if e != nil {
		reg.Issues = append(reg.Issues, "plist_unreadable")
		return nil
	}
	return readPlist(raw, reg)
}

type field struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
	Items   []struct {
		XMLName xml.Name
		Text    string `xml:",chardata"`
	} `xml:",any"`
}

func readPlist(raw []byte, reg *schedule.Registration) []string {
	bad := func() []string { reg.Issues = append(reg.Issues, "plist_invalid"); return nil }
	var doc struct {
		XMLName xml.Name `xml:"plist"`
		Dicts   []struct {
			Fields []field `xml:",any"`
		} `xml:"dict"`
	}
	if xml.Unmarshal(raw, &doc) != nil || len(doc.Dicts) != 1 {
		return bad()
	}
	fields := doc.Dicts[0].Fields
	if len(fields)%2 != 0 {
		return bad()
	}
	var label, program string
	var argv []string
	seen := map[string]bool{}
	for i := 0; i < len(fields); i += 2 {
		k, v := fields[i], fields[i+1]
		if k.XMLName.Local != "key" || seen[k.Text] {
			return bad()
		}
		seen[k.Text] = true
		switch k.Text {
		case "Label", "Program":
			if v.XMLName.Local != "string" || len(v.Items) > 0 {
				return bad()
			}
			if k.Text == "Label" {
				label = v.Text
			} else {
				program = v.Text
			}
		case "ProgramArguments":
			if v.XMLName.Local != "array" {
				return bad()
			}
			for _, it := range v.Items {
				if it.XMLName.Local != "string" {
					return bad()
				}
				argv = append(argv, it.Text)
			}
		}
	}
	if !labelPattern.MatchString(label) {
		return bad()
	}
	if reg.Label != label {
		reg.Issues = append(reg.Issues, "filename_mismatch")
		reg.Label = label
		reg.Ref = refFor(label)
	}
	if program != "" {
		if len(argv) == 0 {
			return []string{program}
		}
		argv[0] = program
	}
	if len(argv) == 0 {
		return bad()
	}
	return argv
}

func readTimer(reg *schedule.Registration, dir string) []string {
	reg.File = filepath.Join(dir, reg.Label+".timer")
	reg.ServiceFile = filepath.Join(dir, reg.Label+".service")
	timer, e := readFile(reg.File)
	switch {
	case errors.Is(e, os.ErrNotExist):
		reg.File = ""
		reg.Issues = append(reg.Issues, "timer_missing")
	case e != nil:
		reg.Issues = append(reg.Issues, "timer_unreadable")
	case !bytes.Contains(timer, []byte("[Timer]")):
		reg.Issues = append(reg.Issues, "timer_invalid")
	default:
		for _, line := range strings.Split(string(timer), "\n") {
			if unit, ok := strings.CutPrefix(strings.TrimSpace(line), "Unit="); ok && unit != reg.Label+".service" {
				reg.Issues = append(reg.Issues, "service_mismatch")
				break
			}
		}
	}
	service, e := readFile(reg.ServiceFile)
	if e != nil {
		if errors.Is(e, os.ErrNotExist) {
			reg.ServiceFile = ""
			reg.Issues = append(reg.Issues, "service_missing")
		} else {
			reg.Issues = append(reg.Issues, "service_unreadable")
		}
		return nil
	}
	var start, section string
	for _, line := range strings.Split(string(service), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = line
		}
		if v, ok := strings.CutPrefix(line, "ExecStart="); ok && section == "[Service]" {
			if start != "" {
				reg.Issues = append(reg.Issues, "service_ambiguous")
				return nil
			}
			start = strings.TrimSpace(v)
		}
	}
	args := systemdArguments(start)
	if len(args) == 0 {
		reg.Issues = append(reg.Issues, "service_invalid")
	}
	return args
}

// Only recognize the absolute executable and simple arguments emitted by dk.
// Never run the command or expand shell syntax, variables or unit specifiers.
func systemdArguments(start string) []string {
	var exe string
	if strings.HasPrefix(start, "\"") {
		prefix, err := strconv.QuotedPrefix(start)
		if err != nil {
			return nil
		}
		exe, err = strconv.Unquote(prefix)
		if err != nil {
			return nil
		}
		start = start[len(prefix):]
		if start != "" && start[0] != ' ' && start[0] != '\t' {
			return nil
		}
	} else {
		exe, start, _ = strings.Cut(start, " ")
	}
	if exe == "" || strings.ContainsAny(strings.NewReplacer("%%", "", "$$", "").Replace(exe), "%$") {
		return nil
	}
	exe = strings.NewReplacer("%%", "%", "$$", "$").Replace(exe)
	return append([]string{exe}, strings.Fields(start)...)
}
