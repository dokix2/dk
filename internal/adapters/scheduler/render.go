package scheduler

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dokix2/dk/internal/schedule"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

type document struct {
	path string
	body []byte
	link bool
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func artifacts(docs []document) []schedule.Artifact {
	var out []schedule.Artifact
	for _, d := range docs {
		out = append(out, schedule.Artifact{Path: d.path, SHA256: digest(d.body)})
	}
	return out
}

func (o Observer) Artifacts(g schedule.Grant) ([]schedule.Artifact, error) {
	if _, e := g.When.Location(); e != nil {
		return nil, e
	}
	if o.osName == "darwin" && !o.localZone(g.When.Timezone) {
		return nil, schedule.ErrZone
	}
	docs, e := o.render(g)
	if e != nil {
		return nil, e
	}
	return artifacts(docs), nil
}

// launchd evaluates calendar triggers in the machine's timezone. An equal
// UTC offset today is not sufficient evidence of matching future DST rules.
func (o Observer) localZone(name string) bool {
	if name == "" || name == "local" {
		return true
	}
	if o.zone != nil {
		return o.zone() == name
	}
	actual, e := filepath.EvalSymlinks("/etc/localtime")
	if e != nil {
		return false
	}
	for _, base := range []string{"/var/db/timezone/zoneinfo", "/usr/share/zoneinfo"} {
		zone, e := filepath.EvalSymlinks(filepath.Join(base, name))
		if e == nil && zone == actual {
			return true
		}
	}
	return false
}

func (o Observer) pathsFor(id string) []string {
	label := schedule.Prefix + id
	switch o.osName {
	case "darwin":
		return []string{filepath.Join(o.paths.Home, "Library", "LaunchAgents", label+".plist")}
	case "linux":
		base := filepath.Join(filepath.Dir(o.paths.Config), "systemd", "user")
		return []string{filepath.Join(base, label+".service"), filepath.Join(base, label+".timer"), filepath.Join(base, "timers.target.wants", label+".timer")}
	}
	return nil
}

func envFor(home, config, data, state, cache string) []string {
	// No inherited session or terminal secrets enter the registration.
	return []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Dir(config), "XDG_DATA_HOME=" + filepath.Dir(data),
		"XDG_STATE_HOME=" + filepath.Dir(state), "XDG_CACHE_HOME=" + filepath.Dir(cache),
		"PATH=" + filepath.Join(home, ".local/bin") + ":/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"}
}

func arguments(g schedule.Grant) []string {
	return []string{g.Host.Path, "schedule", "dispatch", g.Job.ID, "--registration", g.Generation}
}

func (o Observer) render(g schedule.Grant) ([]document, error) {
	p := o.paths
	if !(wire.ScheduledJob{Every: g.When.Every, At: g.When.At, Timezone: g.When.Timezone}).ValidCadence() {
		return nil, schedule.ErrInvalid
	}
	if !schedule.ValidID(g.Job.ID) || g.Job.Plugin == "" || !strings.HasPrefix(g.Job.ID, g.Job.Plugin+".") || !schedule.IsDigest(g.Generation) || g.Host.Path != filepath.Join(p.Home, ".local/bin/dk") {
		return nil, schedule.ErrInvalid
	}
	for _, path := range []string{p.Home, p.Config, p.Data, p.State, p.Cache} {
		if !filepath.IsAbs(path) || path == "/" || !utf8.ValidString(path) || strings.ContainsFunc(path, func(c rune) bool { return !unicode.IsPrint(c) }) {
			return nil, schedule.ErrInvalid
		}
	}
	if strings.Contains(p.Home, ":") {
		return nil, schedule.ErrInvalid
	}
	label := schedule.Prefix + g.Job.ID
	files := o.pathsFor(g.Job.ID)
	argv := arguments(g)
	env := envFor(p.Home, p.Config, p.Data, p.State, p.Cache)
	if o.osName == "darwin" {
		return []document{{path: files[0], body: plistBody(label, p.Home, g.When, argv, env, false)}}, nil
	}
	if o.osName != "linux" {
		return nil, schedule.ErrOS
	}
	title := g.Job.DisplayTitle()
	service, timer := units(label, title, g.When, argv, env)
	return []document{{path: files[0], body: service}, {path: files[1], body: timer}, {path: files[2], body: []byte("../" + label + ".timer"), link: true}}, nil
}

func plistBody(label, home string, c schedule.Cadence, args, env []string, legacyMinute bool) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>`)
	str := func(s string) {
		b.WriteString("<string>")
		_ = xml.EscapeText(&b, []byte(s))
		b.WriteString("</string>")
	}
	b.WriteString("<key>Label</key>")
	str(label)
	b.WriteString("<key>ProgramArguments</key><array>")
	for _, arg := range args {
		str(arg)
	}
	b.WriteString("</array><key>WorkingDirectory</key>")
	str(home)
	b.WriteString("<key>EnvironmentVariables</key><dict>")
	for _, v := range env {
		k, value, _ := strings.Cut(v, "=")
		fmt.Fprintf(&b, "<key>%s</key>", k)
		str(value)
	}
	b.WriteString("</dict><key>RunAtLoad</key><false/><key>KeepAlive</key><false/><key>ProcessType</key><string>Background</string>")
	switch {
	case c.Every == "1m" && !legacyMinute:
		// A launchd interval may start counting again at process exit.
		// Anchor short monitoring windows to each minute. Dispatch still
		// checks elapsed time and excludes concurrent or duplicate runs.
		b.WriteString("<key>StartCalendarInterval</key><array>")
		for minute := range 60 {
			fmt.Fprintf(&b, "<dict><key>Minute</key><integer>%d</integer></dict>", minute)
		}
		b.WriteString("</array>")
	case c.Every != "":
		d, _ := time.ParseDuration(c.Every)
		fmt.Fprintf(&b, "<key>StartInterval</key><integer>%d</integer>", d/time.Second)
	default:
		b.WriteString("<key>StartCalendarInterval</key><array>")
		for _, v := range c.At {
			h, _ := strconv.Atoi(v[:2])
			m, _ := strconv.Atoi(v[3:])
			fmt.Fprintf(&b, "<dict><key>Hour</key><integer>%d</integer><key>Minute</key><integer>%d</integer></dict>", h, m)
		}
		b.WriteString("</array>")
	}
	b.WriteString("</dict></plist>\n")
	return b.Bytes()
}

func units(label, title string, c schedule.Cadence, args, env []string) ([]byte, []byte) {
	escape := func(s string) string { return strings.ReplaceAll(s, "%", "%%") }
	// A trailing backslash continues a unit line, even in a description.
	title = strings.ReplaceAll(escape(title), "\\", "/")
	var service, timer bytes.Buffer
	fmt.Fprintf(&service, "[Unit]\nDescription=%s\n\n[Service]\nType=oneshot\nWorkingDirectory=%%h\nUMask=0077\nTimeoutStartSec=35min\n", title)
	for _, v := range env {
		fmt.Fprintf(&service, "Environment=%s\n", strconv.Quote(escape(v)))
	}
	exe := strconv.Quote(strings.ReplaceAll(escape(args[0]), "$", "$$"))
	fmt.Fprintf(&service, "ExecStart=%s %s\n", exe, strings.Join(args[1:], " "))
	fmt.Fprintf(&timer, "[Unit]\nDescription=%s\n\n[Timer]\nUnit=%s.service\nPersistent=false\nAccuracySec=1s\n", title, label)
	if c.Every != "" {
		d, _ := time.ParseDuration(c.Every)
		fmt.Fprintf(&timer, "OnActiveSec=%ds\nOnUnitActiveSec=%ds\n", d/time.Second, d/time.Second)
	} else {
		zone := ""
		if c.Timezone != "local" {
			zone = " " + c.Timezone
		}
		for _, v := range c.At {
			fmt.Fprintf(&timer, "OnCalendar=*-*-* %s:00%s\n", v, zone)
		}
	}
	timer.WriteString("\n[Install]\nWantedBy=timers.target\n")
	return service.Bytes(), timer.Bytes()
}

func (o Observer) verifiedDocs(g schedule.Grant) ([]document, error) {
	docs, e := o.render(g)
	if e != nil {
		return nil, schedule.ErrConflict
	}
	if slices.Equal(g.Artifacts, artifacts(docs)) {
		return docs, nil
	}
	// Keep an existing one-minute registration verifiable and removable.
	// Only the original bytes matching its own approved digest qualify.
	if o.osName == "darwin" && g.When.Every == "1m" {
		p := o.paths
		env := envFor(p.Home, p.Config, p.Data, p.State, p.Cache)
		docs[0].body = plistBody(schedule.Prefix+g.Job.ID, p.Home, g.When, arguments(g), env, true)
		if slices.Equal(g.Artifacts, artifacts(docs)) {
			return docs, nil
		}
	}
	return nil, schedule.ErrConflict
}
