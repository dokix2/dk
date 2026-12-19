// Package sshhost defines destinations shared by the read-only inventory
// probe and mise's remote transport. It never starts a connection.
package sshhost

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Host struct {
	Host         string `toml:"host" json:"host"`
	User         string `toml:"user" json:"user,omitempty"`
	Port         int    `toml:"port" json:"port,omitempty"`
	IdentityFile string `toml:"identity_file" json:"identity_file,omitempty"`
}

var (
	address    = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,252}$`)
	username   = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)
	ErrInvalid = errors.New("invalid SSH destination")
)

// Validate does not require the reader of a shared template to hold a key.
func (h Host) Validate() error {
	addr, err := netip.ParseAddr(h.Host)
	if !address.MatchString(h.Host) && (err != nil || !addr.Is6() || addr.Zone() != "") ||
		h.User != "" && !username.MatchString(h.User) || h.Port < 0 || h.Port > 65535 {
		return ErrInvalid
	}
	if f := h.IdentityFile; f != "" {
		if !filepath.IsAbs(f) && !strings.HasPrefix(f, "~/") || strings.ContainsAny(f, "\x00\r\n") || filepath.Clean(f) != f {
			return ErrInvalid
		}
	}
	return nil
}

// Endpoint is used for detecting duplicate destinations. No DNS lookup or
// expansion of the user's SSH configuration takes place during listing.
func (h Host) Endpoint() Host {
	h.Host = strings.ToLower(strings.TrimSuffix(h.Host, "."))
	if a, err := netip.ParseAddr(h.Host); err == nil {
		h.Host = a.String()
	}
	if h.Port == 0 {
		h.Port = 22
	}
	h.IdentityFile = ""
	return h
}

// Identity checks an explicit identity file immediately before use.
// OpenSSH itself handles keys configured in ~/.ssh/config.
func (h Host) Identity() (string, error) {
	f := h.IdentityFile
	if f == "" {
		return "", nil
	}
	if strings.HasPrefix(f, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", ErrInvalid
		}
		f = filepath.Join(home, f[2:])
	}
	st, err := os.Stat(f)
	if err != nil || !st.Mode().IsRegular() {
		return "", errors.New("identity unavailable")
	}
	return f, nil
}
