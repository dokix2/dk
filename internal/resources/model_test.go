package resources

import (
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/dependencies"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

// A provider that starts handling "status" as a management command would
// change the meaning of the hook, even if its version is still in range.
func TestStableCommandMeaningAcrossProviderUpgrades(t *testing.T) {
	source := strings.Repeat("b", 64)
	user := Record{Providers: map[string]string{"exporter": source}, ManagerSource: source}
	m := &user.Link.Definition
	m.Manager = "charts"
	m.Key = "dark"
	m.Version = "1.0.0"
	m.Plugins = []wire.Plugin{{ID: "exporter", From: "marketplace", Min: "1.0.0", Before: "2.0.0"}}
	m.Launch = &wire.Launch{Plugin: "exporter", Args: []string{"status"}}
	state := dependencies.Snapshot{
		"charts":   {Source: source, Version: "1.0.0", ManagerProtocol: 1},
		"exporter": {Source: source, Version: "1.0.0"},
		user.ID():  user.Consumer(true),
	}
	next := dependencies.Release{Version: "1.1.0", Source: source, ManagerProtocol: 1}
	if i := dependencies.Check(state, user.ID()); i.Reason != "" {
		t.Fatal(i)
	}
	if i := dependencies.CheckChange(state, "exporter", &next); i.Reason != dependencies.PolicyConflict {
		t.Fatal(i)
	}
	m.Launch.Args[0] = "save"
	state[user.ID()] = user.Consumer(true)
	if i := dependencies.CheckChange(state, "exporter", &next); i.Reason != "" {
		t.Fatal(i)
	}
}
