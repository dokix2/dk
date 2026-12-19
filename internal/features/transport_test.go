package features

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

type fakeTransfer struct {
	calls int
	body  string
}

func (s *fakeTransfer) Accepts(source string, allowLocal bool) bool {
	return source == "example:artifact"
}
func (s *fakeTransfer) Fetch(ctx context.Context, req Transfer, w io.Writer) error {
	s.calls++
	if req.Source != "example:artifact" || req.WorkDir == "" {
		return errors.New("bad request")
	}
	_, err := io.WriteString(w, s.body)
	return err
}

func TestTransportCannotSkipDigestOrActivateDuringPlan(t *testing.T) {
	r := testRegistry(t)
	fake := &fakeTransfer{body: "wrong bytes"}
	r.Transports = Transports{fake}
	body := "#!/bin/sh\nexit 0\n"
	p := newPlan(t, r, manifest("sample", "1.0.0", "example:artifact", body))
	if fake.calls != 0 {
		t.Fatal("download in plan")
	}
	if _, err := r.Install(t.Context(), p); !errors.Is(err, ErrIntegrity) {
		t.Fatal(err)
	}
	if got, err := r.Selected("sample"); err != nil || got.Installed {
		t.Fatal(got, err)
	}
	fake.body = body
	install(t, r, p)
	if fake.calls != 2 {
		t.Fatal("download not retried")
	}
}

func TestSemanticVersionPrecedence(t *testing.T) {
	versions := []string{"1.0.0-alpha", "1.0.0-alpha.2", "1.0.0-alpha.10", "1.0.0-beta", "1.0.0-rc.1", "v1.0.0", "1.9.0", "1.10.0", "2.0.0", "11.0.0", strings.Repeat("9", 64) + ".0.0"}
	for i, a := range versions {
		if !ValidVersion(a) {
			t.Fatal(a)
		}
		for _, b := range versions[:i] {
			if CompareVersions(a, b) <= 0 || CompareVersions(b, a) >= 0 {
				t.Fatal(a, b)
			}
		}
	}
	if CompareVersions("v1.2.3+host2", "1.2.3+host1") != 0 {
		t.Fatal("metadata changed precedence")
	}
}
