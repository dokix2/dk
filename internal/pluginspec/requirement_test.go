package pluginspec

import (
	"encoding/json"
	"testing"
)

func TestRequirements(t *testing.T) {
	valid := Requirement{ID: "provider", From: "self", Min: "1.0.0", Before: "2.0.0"}
	if Validate("consumer", []Requirement{valid}, true) != nil || Validate("consumer", []Requirement{valid}, false) == nil {
		t.Fatal("bad publisher check")
	}
	for _, r := range [][]Requirement{
		{valid, valid},
		{{ID: "consumer", From: "self", Exact: "1.0.0"}},
		{{ID: "core", From: "self", Exact: "1.0.0"}},
		{{ID: "provider", From: "self", Exact: "latest"}},
		{{ID: "provider", From: "self", Exact: "1.0.0", Min: "1.0.0"}},
		{{ID: "provider", From: "marketplace", Min: "1.0.0-rc.1", Before: "2.0.0"}},
		{{ID: "provider", From: "self", Min: "1.0.0", Before: "1.0.0"}},
		{{ID: "provider", From: "self", Min: "2.0.0", Before: "1.0.0"}},
		{{ID: "provider", From: "random", Min: "1.0.0", Before: "2.0.0", Optional: true}},
	} {
		if Validate("consumer", r, true) == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	for version, expected := range map[string]bool{"1": false, "1.0.0": true, "v1.0.0": true, "1.1.0-rc.2": false, "1.9.0+build": true, "2.0.0": false} {
		if valid.Matches(version) != expected {
			t.Errorf("bad version: %s", version)
		}
	}
	rc := Requirement{ID: "provider", From: "marketplace", Exact: "1.1.0-rc.2"}
	if !rc.Matches("v1.1.0-rc.2") || rc.Matches("1.1.0") {
		t.Fatal("bad prerelease match")
	}
	for _, js := range []string{
		`{"id":"a","exact":"1.0.0","min":"","from":"self"}`,
		`{"id":"a","min":"1.0.0","before":"2.0.0","exact":"","from":"self"}`,
		`{"id":"a","exact":"1.0.0","from":"self","unexpected":false}`,
	} {
		var req Requirement
		if json.Unmarshal([]byte(js), &req) == nil {
			t.Error(js)
		}
	}
}
