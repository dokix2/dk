package mise

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/dokix2/dk/internal/coretools"
)

// Pinned together with Version. Never use a checksum supplied by an untrusted
// environment repository to bootstrap the installer. Digests are for the raw
// macOS and glibc Linux assets of jdx/mise v2026.12.9.
var pins = map[string]string{
	"macos-arm64": "39cca66e14c44bdb6611dad32b44ae8c8dfd1c35302998af969c325118d08acd",
	"macos-x64":   "57decc25905a816953c4744ecc5cf89fefae2a8339e4d2bc49891a4ea1c7ac23",
	"linux-arm64": "fac352988badfe4f15f86e7e1e8667918200a459e1b4720b106fecbebc0eff51",
	"linux-x64":   "36e459756b4bbd30597f8218d87accd675a1ce41fc3494d9e7bb751966cf0d03",
}

func releaseKey() string {
	return strings.ReplaceAll(strings.ReplaceAll(runtime.GOOS+"-"+runtime.GOARCH, "darwin", "macos"), "amd64", "x64")
}

func ReleaseName(version string) string { return "mise-v" + version + "-" + releaseKey() }

func Install(ctx context.Context, home, source string) (string, error) {
	key := releaseKey()
	hash, ok := pins[key]
	if !ok {
		return "", errors.New("no pinned mise release for this platform")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) || filepath.Clean(home) == "/" {
		return "", errors.New("invalid home directory")
	}
	for _, sub := range []string{".local", ".local/bin"} {
		st, err := os.Lstat(filepath.Join(home, sub))
		if err != nil && !os.IsNotExist(err) || err == nil && !st.IsDir() {
			return "", errors.New("mise installer requires real directories under HOME")
		}
	}
	dest := filepath.Join(home, ".local/bin/mise")
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		return "", errors.New("mise destination already exists or cannot be checked")
	}
	var reader io.ReadCloser
	if source != "" {
		info, err := os.Lstat(source)
		if err != nil || !info.Mode().IsRegular() {
			return "", errors.New("expected a regular mise release file")
		}
		f, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return "", err
		}
		st, err := f.Stat()
		if err != nil || !os.SameFile(st, info) {
			f.Close()
			return "", errors.New("local release file changed")
		}
		reader = f
	} else {
		return InstallRelease(ctx, dest, Version, hash)
	}
	defer reader.Close()
	if err := installVerified(ctx, dest, reader, hash); err != nil {
		return "", err
	}
	return dest, nil
}

// InstallRelease verifies the target platform, version and reviewed checksum.
// The API supplies only release metadata. The download host is fixed here.
func InstallRelease(ctx context.Context, dest, version, hash string) (string, error) {
	if !coretools.Version(version) || coretools.Compare(version, Version) < 0 || !filepath.IsAbs(dest) || filepath.Base(dest) != "mise" {
		return "", errors.New("invalid mise release")
	}
	if b, err := hex.DecodeString(hash); err != nil || len(b) != sha256.Size || pins[releaseKey()] == "" || version == Version && hash != pins[releaseKey()] {
		return "", errors.New("invalid mise checksum for this platform")
	}
	if _, err := os.Lstat(dest); err == nil {
		if err = verifyInstalled(dest, hash); err != nil {
			return "", err
		}
		return dest, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	url := "https://github.com/jdx/mise/releases/download/v" + version + "/" + ReleaseName(version)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	client := http.Client{Timeout: 8 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("unsupported redirect")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("mise download failed")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return "", errors.New("mise release unavailable")
	}
	defer resp.Body.Close()
	if err := installVerified(ctx, dest, resp.Body, hash); err != nil {
		return "", err
	}
	return dest, nil
}

func installVerified(ctx context.Context, dest string, r io.Reader, expected string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".mise-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	if n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, (256<<20)+1)); n > 256<<20 {
		return errors.New("oversized release")
	} else if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != expected {
		return errors.New("mise release SHA-256 mismatch")
	}
	if err = f.Chmod(0755); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Link(f.Name(), dest)
}

// The verification path cannot install a missing file. In particular a
// user may have removed the old copy while a download was in progress.
func verifyInstalled(path, expected string) error {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 || st.Size() > 256<<20 {
		return errors.New("conflicting mise release file")
	}
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, (256<<20)+1)); err != nil || n != st.Size() || hex.EncodeToString(h.Sum(nil)) != expected {
		return errors.New("altered mise release")
	}
	return nil
}

// Upgrade replaces the one standalone Linux installation only after both
// the existing and incoming files match official platform release digests.
func Upgrade(ctx context.Context, home string, current, next coretools.Release) error {
	if runtime.GOOS != "linux" || !coretools.Version(current.Version) || !coretools.Version(next.Version) || coretools.Compare(current.Version, next.Version) >= 0 {
		return errors.New("unsupported standalone upgrade")
	}
	dest := filepath.Join(home, ".local/bin/mise")
	if !coretools.Native.Owned(home, "mise") {
		return errors.New("unrecognized mise path")
	}
	before, err := os.Lstat(dest)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0022 != 0 {
		return errors.New("unsafe mise executable")
	}
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".dk-mise-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	candidate, err := InstallRelease(ctx, filepath.Join(stage, "mise"), next.Version, next.SHA256)
	if err != nil {
		return err
	}
	client := Client{Bin: candidate, Dir: stage, Home: stage}
	version, err := client.Check(ctx)
	if err != nil || version != next.Version {
		return errors.New("invalid mise executable")
	}
	if current.Version == Version && current.SHA256 != pins[releaseKey()] {
		return errors.New("unexpected original mise checksum")
	}
	if err := verifyInstalled(dest, current.SHA256); err != nil {
		return err
	}
	after, err := os.Lstat(dest)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || ctx.Err() != nil {
		return errors.New("mise changed during upgrade")
	}
	return os.Rename(candidate, dest)
}
