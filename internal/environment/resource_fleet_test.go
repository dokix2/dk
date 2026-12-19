package environment

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/adapters/remote"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

type resourceReply []byte

func (b resourceReply) SyncResources(context.Context, string, remote.ResourceSync) (json.RawMessage, error) {
	return json.RawMessage(b), nil
}

func TestResourceFleetChecksTheEnvelopeAndReviewedRows(t *testing.T) {
	q := ResourceRequest{Manager: "charts", Action: "sync", Item: "chart/summary", Targets: []string{"dark"}, Expect: "other"}
	plan := strings.Repeat("b", 64)
	makeReport := func() ResourceReport {
		row := ResourceRow{Item: q.Item, Target: "dark", Version: "1.0.0", Desired: "1.1.0", Content: strings.Repeat("1", 64), Revision: strings.Repeat("a", 40), Source: strings.Repeat("2", 64), Action: "update", State: "pending"}
		return ResourceReport{Schema: Schema, Manager: q.Manager, Action: q.Action, Machine: q.Expect, PlanID: plan, Items: []ResourceRow{row}, State: "changes", CanApply: true}
	}
	if !validResourceReply(q, "", makeReport()) {
		t.Fatal("rejected preview")
	}
	complete := makeReport()
	complete.Items[0].State = "ready"
	complete.summarize()
	if !validResourceReply(q, plan, complete) || validResourceReply(q, strings.Repeat("e", 64), complete) || validResourceReply(q, plan, makeReport()) {
		t.Fatal("wrong application receipt")
	}
	for name, mutate := range map[string]func(*ResourceReport){
		"machine":          func(r *ResourceReport) { r.Machine = "controller" },
		"children":         func(r *ResourceReport) { r.Results = []ResourceReport{makeReport()} },
		"duplicate":        func(r *ResourceReport) { r.Items = append(r.Items, r.Items[0]) },
		"unselected":       func(r *ResourceReport) { r.Items[0].Target = "light" },
		"action":           func(r *ResourceReport) { r.Items[0].Action = "publish" },
		"bad status":       func(r *ResourceReport) { r.State = "ok" },
		"hidden plan":      func(r *ResourceReport) { r.CanApply = false },
		"unknown digest":   func(r *ResourceReport) { r.Items[0].Content = "" },
		"terminal control": func(r *ResourceReport) { r.Items[0].Version = "\x1b[A" },
		"launch":           func(r *ResourceReport) { r.Items[0].Launch = &wire.Launch{Tool: "../bad", Args: []string{}} },
		"local path": func(r *ResourceReport) {
			r.Dependencies = []Item{{ID: "tool:node", State: "ready", Path: "/local/bin/node"}}
		},
		"bad dependency": func(r *ResourceReport) {
			r.Dependencies = []Item{{ID: "tool:node", State: "ready", Candidates: []string{"a\nb"}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := makeReport()
			mutate(&r)
			b, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			s := ResourceService{Remote: resourceReply(b)}
			if v := s.syncOne(t.Context(), "controller", q, ""); v.Reason != "invalid_reply" || v.CanApply {
				t.Fatal(v)
			}
			if v := s.syncOne(t.Context(), "controller", q, plan); v.Reason != "apply_unknown" || v.CanApply {
				t.Fatal(v)
			}
		})
	}
	for _, field := range []string{"Content", "Revision", "Source", "Item"} {
		a, b := makeReport(), makeReport()
		row := &b.Items[0]
		switch field {
		case "Content":
			row.Content = strings.Repeat("9", 64)
		case "Revision":
			row.Revision = strings.Repeat("f", 40)
		case "Source":
			row.Source = strings.Repeat("b", 64)
			row.Revision = strings.Repeat("f", 40)
		case "Item":
			row.Item = "chart/other"
			row.Content = strings.Repeat("9", 64)
		}
		if consistentSources([]ResourceReport{a, b}) != (field == "Source" || field == "Item") {
			t.Fatal(field)
		}
	}
}
