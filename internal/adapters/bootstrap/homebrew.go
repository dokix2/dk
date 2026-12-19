package bootstrap

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Review and update the official script and digest together. Never execute a
// moving branch or a partial download. Brew manages its own package versions.
const brewCommit = "6096e4c85b4908be92dafd6e9a49633622a0003e"
const brewSHA256 = "1a3e980f037257256f665a6dd3a67091d6f760e62459ea73c1bbd2e454c6530b"
const brewURL = "https://raw.githubusercontent.com/Homebrew/install/" + brewCommit + "/install.sh"

func verifiedScript(reader io.Reader, digest string) ([]byte, error) {
	const limit = 512 << 10
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil || len(body) == 0 || len(body) > limit || fmt.Sprintf("%x", sha256.Sum256(body)) != digest {
		return nil, errors.New("Homebrew installer failed SHA-256 verification")
	}
	return body, nil
}

func downloadHomebrew(ctx context.Context) (string, func(), error) {
	req, err := http.NewRequestWithContext(ctx, "GET", brewURL, nil)
	if err != nil {
		return "", nil, err
	}
	client := http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, errors.New("Homebrew installer download failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, errors.New("Homebrew installer unavailable")
	}
	data, err := verifiedScript(resp.Body, brewSHA256)
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", "dk-homebrew-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	path := filepath.Join(dir, "install.sh")
	if err := os.WriteFile(path, data, 0600); err != nil {
		cleanup()
		return "", nil, err
	}
	return path, cleanup, nil
}
