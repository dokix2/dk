package features

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/pluginspec"
)

func TestDirectDependencyManifest(t *testing.T) {
	r := testRegistry(t)
	file := filepath.Join(t.TempDir(), "manifest.json")
	doc := Document{Schema: 2, Manifest: manifest("report", "1.0.0", "run", "demo")}
	doc.RequiresPlugins = []pluginspec.Requirement{{ID: "wiki", From: "marketplace", Min: "1.0.0", Before: "2.0.0"}}
	raw, err := json.Marshal(doc)
	checked(t, err)
	checked(t, os.WriteFile(file, raw, 0600))
	plan, err := r.Plan(file, doc.ID, doc.Version)
	checked(t, err)
	if _, err = r.Install(t.Context(), plan); !errors.Is(err, ErrConflict) {
		t.Fatal("skipped environment review", err)
	}
	if _, err = os.Stat(r.Root); !os.IsNotExist(err) {
		t.Fatal("unsafe install created registry")
	}
	for _, pair := range [][2]string{
		{`"schema":2`, `"schema":1`},
		{`"marketplace"`, `"self"`},
		{`"id":"wiki"`, `"id":"wiki","id":"other"`},
		{`"requires_plugins":`, `"requires_plugins":null,"requires_plugins":`},
		{`"marketplace"`, `"marketplace","ignored":true`},
		{`"phase":"setup"`, `"phase":"arbitrary"`},
	} {
		bad := strings.Replace(string(raw), pair[0], pair[1], 1)
		if bad == string(raw) {
			t.Fatal(pair)
		}
		checked(t, os.WriteFile(file, []byte(bad), 0600))
		if _, e := r.Plan(file, doc.ID, doc.Version); !errors.Is(e, ErrIntegrity) {
			t.Fatal("accepted invalid direct declaration", bad, e)
		}
	}
}
