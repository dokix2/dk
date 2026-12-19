package environment

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
	"golang.org/x/sys/unix"
)

// SelfReport identifies the supplied executable and the current installation.
type SelfReport struct {
	Schema   int    `json:"schema"`
	Platform string `json:"platform"`
	Version  string `json:"version"`
	Path     string `json:"path"`
	Current  string `json:"current_sha256,omitempty"`
	Target   string `json:"target_sha256"`
	Action   string `json:"action"`
	State    string `json:"state"`
	PlanID   string `json:"plan_id"`
}

const maxDKSize = 256 << 20

func selfStamp(f *os.File, identity *debug.BuildInfo, installed bool) (fileStamp, error) {
	invalid := errors.New("expected a compatible dk executable")
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > maxDKSize || st.Mode().Perm()&0111 == 0 {
		return fileStamp{}, invalid
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || installed && (sys.Uid != uint32(os.Geteuid()) || sys.Nlink != 1 || st.Mode().Perm()&0022 != 0) {
		return fileStamp{}, errors.New("unsafe existing dk installation")
	}
	info, err := buildinfo.Read(f)
	if err != nil || identity == nil || info.Path == "" || info.Path != identity.Path || info.Main.Path != identity.Main.Path {
		return fileStamp{}, errors.New("unrecognized dk installation, review migration before replacing it")
	}
	var goos, goarch string
	for _, setting := range info.Settings {
		switch setting.Key {
		case "GOOS":
			goos = setting.Value
		case "GOARCH":
			goarch = setting.Value
		}
	}
	if goos != runtime.GOOS || goarch != runtime.GOARCH {
		return fileStamp{}, errors.New("dk executable is for a different platform")
	}
	if _, err = f.Seek(0, 0); err != nil {
		return fileStamp{}, err
	}
	sum := sha256.New()
	if n, e := io.Copy(sum, io.LimitReader(f, maxDKSize+1)); e != nil || n != st.Size() {
		return fileStamp{}, invalid
	}
	after, err := f.Stat()
	if err != nil || after.Size() != st.Size() || !after.ModTime().Equal(st.ModTime()) {
		return fileStamp{}, errors.New("dk file changed while reading")
	}
	return fileStamp{Hash: fmt.Sprintf("%x", sum.Sum(nil)), Identity: fmt.Sprintf("%d:%d", sys.Dev, sys.Ino)}, nil
}

func selfAt(dir *os.File, base string, identity *debug.BuildInfo) (fileStamp, error) {
	fd, err := unix.Openat(int(dir.Fd()), base, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ENOENT) {
		return fileStamp{}, nil
	}
	if err != nil {
		return fileStamp{}, err
	}
	f := os.NewFile(uintptr(fd), base)
	defer f.Close()
	return selfStamp(f, identity, true)
}

// InstallSelf publishes the running binary without downloading a release,
// updating other tools, or reading an environment profile.
func InstallSelf(ctx context.Context, p config.Paths, q CoreRequest) (SelfReport, error) {
	r := SelfReport{Schema: Schema, Platform: Platform, Path: filepath.Join(p.Home, ".local/bin/dk"), Version: q.DKVersion, Action: "install", State: "changes"}
	if q.Tool != "" || q.Version != "" || q.PlanID != "" && (!q.Yes || !validSHA256(q.PlanID)) {
		return r, errors.New("usage: dk core install-self [--plan-id ID] [--yes] [--json]")
	}
	if q.Yes {
		unlock, err := Lock(p)
		if err != nil {
			return r, err
		}
		defer unlock()
	}
	source, err := os.Executable()
	if err != nil {
		return r, err
	}
	src, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return r, err
	}
	defer src.Close()
	identity, ok := debug.ReadBuildInfo()
	if !ok {
		return r, errors.New("missing dk build identity")
	}
	incoming, err := selfStamp(src, identity, false)
	if err != nil {
		return r, err
	}
	r.Target = incoming.Hash
	inv := coretools.Native.Discover(p.Home, p.Data, "dk")
	if inv.Reason != "" && inv.Reason != "not_on_path" {
		return r, errors.New("another dk installation exists or the destination is unsafe, review dk inspect bootstrap")
	}
	var before fileStamp
	dir, err := fileParent(p.Home, r.Path, false)
	if err == nil {
		before, err = selfAt(dir, "dk", identity)
		dir.Close()
		if err != nil {
			return r, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return r, err
	}
	r.Current = before.Hash
	if r.Current == r.Target {
		r.State, r.Action = "ok", "noop"
	} else if r.Current != "" {
		r.Action = "replace"
	}
	if r.Action != "noop" {
		jobs, e := activeScheduleIDs(p)
		if e != nil {
			return r, e
		}
		if len(jobs) > 0 {
			return r, ErrSchedulesInUse
		}
	}
	data, _ := json.Marshal([]any{r, before.Identity})
	r.PlanID = fmt.Sprintf("%x", sha256.Sum256(data))
	if q.PlanID != "" && q.PlanID != r.PlanID {
		return SelfReport{}, fmt.Errorf("dk installation %w, preview again", ErrPlanChanged)
	}
	if !q.Yes || r.Action == "noop" || ctx.Err() != nil {
		return r, ctx.Err()
	}
	if err = publishSelf(ctx, p.Home, src, identity, before, r); err != nil {
		return r, err
	}
	r.State = "ok"
	return r, nil
}

// Stage in the destination directory. A replacement uses atomic exchange
// so that the previous file remains available until the swap is verified.
func publishSelf(ctx context.Context, home string, src *os.File, id *debug.BuildInfo, before fileStamp, r SelfReport) error {
	dir, err := fileParent(home, r.Path, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	fd := int(dir.Fd())
	scratch := ".dk-install-" + rand.Text()
	handle, err := unix.Openat(fd, scratch, unix.O_EXCL|unix.O_WRONLY|unix.O_CREAT|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	clean := true
	defer func() {
		if clean {
			_ = unix.Unlinkat(fd, scratch, 0)
		}
	}()
	stage := os.NewFile(uintptr(handle), scratch)
	if _, err = src.Seek(0, 0); err == nil {
		_, err = io.Copy(stage, io.LimitReader(src, maxDKSize+1))
	}
	if err == nil {
		err = stage.Chmod(0755)
	}
	if err == nil {
		err = stage.Sync()
	}
	if err = errors.Join(err, stage.Close()); err != nil {
		return err
	}
	staged, err := selfAt(dir, scratch, id)
	if err != nil || staged.Hash != r.Target {
		return errors.New("dk staging checksum mismatch")
	}
	if r.Version != "" {
		tmp, err := os.MkdirTemp("", "dk-self-check-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		out, err := platform.Run(ctx, 12*time.Second, 4096, tmp, []string{"HOME=" + tmp, "PATH=/usr/bin:/bin"}, filepath.Join(filepath.Dir(r.Path), scratch), "version")
		if err != nil || strings.TrimSpace(string(out)) != r.Version {
			return errors.New("staged dk version check failed")
		}
	}
	stale := errors.New("dk changed during installation, preview again")
	if current, e := selfAt(dir, "dk", id); e != nil || current != before || ctx.Err() != nil {
		return stale
	}
	if before.Hash == "" {
		if err := platform.RenameExclusiveAt(fd, scratch, fd, "dk"); err != nil {
			return err
		}
		clean = false
	} else {
		if err := platform.ExchangeAt(fd, scratch, fd, "dk"); err != nil {
			return err
		}
		clean = false
		old, e := selfAt(dir, scratch, id)
		if e != nil || old != before {
			if active, err := selfAt(dir, "dk", id); err == nil && active == staged && platform.ExchangeAt(fd, scratch, fd, "dk") == nil {
				clean = true
				return stale
			}
			return fmt.Errorf("dk changed during installation, inspect %s", filepath.Join(dir.Name(), scratch))
		}
	}
	current, err := selfAt(dir, "dk", id)
	if err != nil || current != staged {
		if before.Hash != "" {
			return fmt.Errorf("dk verification failed, previous file preserved at %s", filepath.Join(dir.Name(), scratch))
		}
		return errors.New("dk installation verification failed")
	}
	clean = before.Hash != ""
	return nil
}
