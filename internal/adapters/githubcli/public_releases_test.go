package githubcli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestPublicReleaseNoCredentials(t *testing.T) {
	t.Setenv("GH_TOKEN", "unused")
	t.Setenv("GITHUB_TOKEN", "unused")
	t.Setenv("PATH", t.TempDir())
	const base = "https://api.github.com/repos/team/cli/releases/"
	const download = "https://release-assets.githubusercontent.com/files/one"
	c := PublicReleases{transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
		switch r.URL.String() {
		case base + "latest", base + "tags/v1.2.3":
			if r.Header.Get("Accept") != "application/vnd.github+json" {
				t.Fatal(r.Header)
			}
			return response(200, fixture), nil
		case base + "assets/31":
			if r.Header.Get("Accept") != "application/octet-stream" {
				t.Fatal(r.Header)
			}
			res := response(302, "")
			res.Header.Set("Location", download)
			return res, nil
		case download, base + "assets/32":
			return response(200, "A\x00BCD"), nil
		default:
			t.Fatal(r.URL)
			return nil, errors.New("unexpected URL")
		}
	})}
	for _, version := range []string{"", "1.2.3"} {
		r, err := c.Resolve(t.Context(), "github:Team/CLI", version, "dk-test")
		if err != nil || r.Source != "github:team/cli" || r.ReleaseID != 91 || r.AssetID != 31 || r.Version != "1.2.3" {
			t.Fatal(r, err)
		}
	}
	for _, id := range []int64{31, 32} {
		var buf bytes.Buffer
		if err := c.Fetch(t.Context(), "github:Team/CLI", id, &buf); err != nil || buf.String() != "A\x00BCD" {
			t.Fatal(buf.String(), err)
		}
	}
}

func TestPublicReleaseRefusals(t *testing.T) {
	const source = "github:team/cli"
	c := PublicReleases{transport: roundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid selector reached the network")
		return nil, nil
	})}
	for _, input := range []string{"github:../cli", "github:team/cli#tag", "github:team/cli/extra"} {
		if _, err := c.Resolve(t.Context(), input, "", "dk-test"); err == nil {
			t.Fatal(input)
		}
		if err := c.Fetch(t.Context(), input, 31, io.Discard); err == nil {
			t.Fatal(input)
		}
	}
	if _, err := c.Resolve(t.Context(), source, "1.0.0/other", "dk-test"); err == nil {
		t.Fatal("invalid version")
	}
	if err := c.Fetch(t.Context(), source, 0, io.Discard); err == nil {
		t.Fatal("invalid ID")
	}
	for _, location := range []string{
		"http://release-assets.githubusercontent.com/download", "https://elsewhere.example",
		"https://user@objects.githubusercontent.com/", "https://objects.githubusercontent.com:8080/",
		"https://objects.githubusercontent.com.example.org/",
	} {
		c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "api.github.com" {
				t.Fatal("unexpected redirect")
			}
			resp := response(302, "")
			resp.Header.Set("Location", location)
			return resp, nil
		})
		if err := c.Fetch(t.Context(), source, 31, io.Discard); err == nil {
			t.Fatal(location)
		}
	}
	for _, res := range []*http.Response{
		response(200, fixture+strings.Repeat(" ", 2<<20)), response(200, "bad data"),
		response(302, ""), response(404, "private body"), response(429, "private body"),
	} {
		c.transport = roundTrip(func(*http.Request) (*http.Response, error) { return res, nil })
		_, err := c.Resolve(t.Context(), source, "", "dk-test")
		if err == nil || strings.Contains(err.Error(), "private body") {
			t.Fatal(err)
		}
	}
	c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("private diagnostic")
	})
	if err := c.Fetch(t.Context(), source, 31, io.Discard); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Resolve(ctx, source, "", "dk-test"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
