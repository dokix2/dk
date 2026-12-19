package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

type Paths struct{ Home, Config, Data, State, Cache string }

func PathsForUser() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	return PathsForHome(home)
}

func PathsForHome(home string) (Paths, error) {
	base := func(key, fallback string) (string, error) {
		p := os.Getenv(key)
		if p == "" {
			p = filepath.Join(home, fallback)
		}
		if !filepath.IsAbs(p) {
			return "", fmt.Errorf("%s must be absolute", key)
		}
		return p, nil
	}
	c, e := base("XDG_CONFIG_HOME", ".config")
	if e != nil {
		return Paths{}, e
	}
	d, e := base("XDG_DATA_HOME", ".local/share")
	if e != nil {
		return Paths{}, e
	}
	s, e := base("XDG_STATE_HOME", ".local/state")
	if e != nil {
		return Paths{}, e
	}
	k, e := base("XDG_CACHE_HOME", ".cache")
	if e != nil {
		return Paths{}, e
	}
	return Paths{home, filepath.Join(c, "dk"), filepath.Join(d, "dk"), filepath.Join(s, "dk"), filepath.Join(k, "dk")}, nil
}

func PrivateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return os.Chmod(path, 0700)
}

func Write(path string, b []byte) error {
	if err := PrivateDir(filepath.Dir(path)); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".dk-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func ReadJSON(path string, dst any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err = d.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON in %s: %w", path, err)
	}
	var extra any
	if err = d.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing JSON in %s", path)
	}
	return nil
}
func WriteJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return Write(path, append(b, '\n'))
}

var ErrLocked = errors.New("another operation is running")

func Lock(path string) (func(), error) {
	if err := PrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("%w (%s)", ErrLocked, path)
		}
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}
