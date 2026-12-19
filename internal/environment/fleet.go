package environment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/adapters/remote"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/platform"
)

type Request struct {
	Plugin                                             PluginOptions
	install                                            *pluginInstall
	Action, Feature, Machine, Revision, PlanID, Expect string
	DKVersion                                          string
	Local, All, Yes                                    bool
	With                                               string
	Only                                               bool
	Picker                                             PackagePicker
	Apps                                               AppProvider
	AutoPick                                           bool
	Select, Targets                                    []string
}

func (q Request) Validate() error {
	if q.Action != "status" && q.Action != "plan" && q.Action != "setup" {
		return errors.New("expected status, plan or setup")
	}
	if q.Machine != "" && !idPattern.MatchString(q.Machine) || q.Expect != "" && !idPattern.MatchString(q.Expect) {
		return errors.New("invalid machine")
	}
	if q.All && q.Machine != "" || q.Local && (q.All || q.Machine != "") || q.Expect != "" && !q.Local {
		return errors.New("use one target: --all, --machine or --local")
	}
	if q.Feature != "" && !ValidFeatureName(q.Feature) {
		return errors.New("invalid feature ID")
	}
	if err := q.validateOptions(); err != nil {
		return err
	}
	if err := q.validateChoices(); err != nil {
		return err
	}
	if q.Action != "setup" && (q.Yes || q.PlanID != "") {
		return errors.New("--yes and --plan-id require setup")
	}
	if q.PlanID != "" {
		if !q.Yes {
			return errors.New("--plan-id requires explicit --yes")
		}
		if b, err := hex.DecodeString(q.PlanID); err != nil || len(b) != sha256.Size {
			return errors.New("invalid plan ID")
		}
	}
	if q.Revision != "" && !revisionPattern.MatchString(q.Revision) {
		return errors.New("provide a full commit ID")
	}
	return nil
}

func Execute(ctx context.Context, p config.Paths, q Request) (Report, error) {
	if err := q.Validate(); err != nil {
		return Report{}, err
	}
	q.Select = slices.Sorted(slices.Values(q.Select))
	if len(q.Targets) == 1 {
		q.Machine, q.Targets = q.Targets[0], nil
	}
	r, err := execute(ctx, p, q)
	if err == nil && q.Action == "plan" {
		r.CanApply = r.PlanID != "" && r.HasApplicableChanges()
	}
	if err != nil && q.Expect != "" {
		// Never echo repository paths or raw program output across SSH.
		r = newReport(q.Action)
		r.DKVersion = q.DKVersion
		r.Machine = q.Expect
		r.Revision = q.Revision
		r.State = "partial"
		r.Reason = "environment_unavailable"
		if b, e := ReadBinding(p); e != nil {
			r.Reason = "not_bound"
		} else if b.Machine != q.Expect {
			r.Reason = "wrong_machine"
		} else if errors.Is(err, errRevision) {
			r.Reason = "revision_unavailable"
		} else if errors.Is(err, config.ErrLocked) {
			r.Reason = "busy"
		} else if errors.Is(err, ErrPlanChanged) {
			r.Reason = "plan_changed"
		}
		return r, nil
	}
	return r, err
}

func execute(ctx context.Context, p config.Paths, q Request) (Report, error) {
	b, err := ReadBinding(p)
	if err != nil {
		return Report{}, err
	}
	if q.Expect != "" && b.Machine != q.Expect {
		return Report{}, errors.New("wrong target machine")
	}
	s, err := openSnapshot(ctx, p, b, q.Revision, q.Expect != "" && q.Local)
	if err != nil {
		return Report{}, err
	}
	defer s.Close()
	c, err := Load(s)
	if err != nil {
		return Report{}, err
	}
	if q.With != "" {
		if err := c.checkOptions(q.With); err != nil {
			return Report{}, err
		}
	}
	fleet := q.All || len(q.Targets) > 0
	if !fleet && (q.Machine == "" || q.Machine == b.Machine) {
		return executeLocal(ctx, p, b, s, c, q)
	}
	hosts := c.Mise.Bootstrap.Remote.Hosts
	targets := machineNames(c, b.Machine)
	if len(q.Targets) > 0 {
		for _, name := range q.Targets {
			if _, ok := hosts[name]; !ok && name != b.Machine {
				return Report{}, errors.New("unknown machine")
			}
		}
		targets = slices.Sorted(slices.Values(q.Targets))
	}
	client := remote.Client{Mise: platform.Lookup(p.Home, "mise"), Inventory: hosts}
	var issue string
	if !fleet || len(targets) > 1 {
		issue = controllerCheck(ctx, p, client.Mise)
	}
	if !fleet {
		if _, ok := hosts[q.Machine]; !ok {
			return Report{}, errors.New("unknown machine")
		}
		if issue != "" {
			return failureRow(q.Machine, s.Revision, q.Action, issue), nil
		}
		return remoteOne(ctx, client, s.Revision, q.Machine, q), ctx.Err()
	}
	run := func(request Request, plans map[string]string) (Report, error) {
		r := newReport(request.Action)
		r.Platform = ""
		r.Scope = "fleet"
		r.Revision = s.Revision
		r.Results = make([]Report, len(targets))
		var wg sync.WaitGroup
		for k := 0; k < min(3, len(targets)); k++ {
			wg.Go(func() {
				for i := k; i < len(targets); i += 3 {
					host := targets[i]
					req := request
					req.PlanID = plans[host]
					if host == b.Machine {
						row, e := executeLocal(ctx, p, b, s, c, req)
						if e != nil {
							row = failureRow(host, s.Revision, req.Action, "local_failed")
						}
						r.Results[i] = row
					} else if issue != "" {
						r.Results[i] = failureRow(host, s.Revision, req.Action, issue)
					} else {
						r.Results[i] = remoteOne(ctx, client, s.Revision, host, req)
					}
				}
			})
		}
		wg.Wait()
		var digests []string
		for _, row := range r.Results {
			digests = append(digests, row.Machine, row.PlanID, row.State, row.Reason)
			if row.State == "partial" {
				r.State = "partial"
			} else if row.State == "changes" && r.State == "ok" {
				r.State = "changes"
			}
		}
		data, _ := json.Marshal([]any{s.Revision, request.Feature, digests})
		h := sha256.Sum256(data)
		r.PlanID = hex.EncodeToString(h[:])
		if request.PlanID != "" {
			// Execution changes row states. Report the reviewed plan's ID,
			// not a digest of its post-apply results.
			r.PlanID = request.PlanID
		}
		return r, ctx.Err()
	}
	var plans map[string]string
	if q.PlanID != "" {
		review := q
		review.Action, review.PlanID, review.Yes = "plan", "", false
		preview, err := run(review, nil)
		if err != nil {
			return Report{}, err
		}
		if preview.PlanID != q.PlanID {
			return Report{}, fmt.Errorf("fleet %w; review the selected machines again", ErrPlanChanged)
		}
		plans = map[string]string{}
		for _, row := range preview.Results {
			if row.PlanID == "" {
				return Report{}, fmt.Errorf("%w, cannot approve an unverified target: %s", ErrPlanChanged, row.Machine)
			}
			plans[row.Machine] = row.PlanID
		}
	}
	return run(q, plans)
}
func failureRow(machine, revision, action, code string) Report {
	r := newReport(action)
	r.Machine = machine
	r.Revision = revision
	r.Platform = ""
	r.State = "partial"
	r.Reason = code
	return r
}
func controllerCheck(ctx context.Context, p config.Paths, bin string) string {
	if !filepath.IsAbs(bin) {
		return "mise_missing"
	}
	tmp, err := os.MkdirTemp("", "dk-controller-")
	if err != nil {
		return "temporary_directory"
	}
	defer os.RemoveAll(tmp)
	if _, err = (mise.Client{Bin: bin, Dir: tmp, Home: p.Home}).Check(ctx); err != nil {
		return "mise_unsupported"
	}
	return ""
}
func remoteOne(ctx context.Context, client remote.Client, revision, host string, q Request) Report {
	if !filepath.IsAbs(client.Mise) {
		return failureRow(host, revision, q.Action, "mise_missing")
	}
	result, err := client.Run(ctx, host, remote.Request{Action: q.Action, Revision: revision, Feature: q.Feature, PlanID: q.PlanID, Yes: q.Yes, With: q.With, Only: q.Only, Select: q.Select})
	if err != nil {
		return failureRow(host, revision, q.Action, remote.Code(err))
	}
	var row Report
	if json.Unmarshal(result.JSON, &row) != nil || row.Scope != "local" || len(row.Results) > 0 || (row.State != "ok" && row.State != "changes" && row.State != "partial") {
		return failureRow(host, revision, q.Action, "protocol")
	}
	if !validRemoteReport(row, result.ExitCode, q) {
		return failureRow(host, revision, q.Action, "protocol")
	}
	return row
}
func Provision(ctx context.Context, p config.Paths, machine string, bundle remote.Bundle) error {
	_, err := ProvisionChange(ctx, p, machine, bundle, Request{Yes: true})
	return err
}

type ProvisionReport struct {
	Change
	Revision string        `json:"revision"`
	Bundle   remote.Bundle `json:"bundle"`
}

func ProvisionChange(ctx context.Context, p config.Paths, machine string, bundle remote.Bundle, q Request) (ProvisionReport, error) {
	var r ProvisionReport
	if strings.HasPrefix(bundle.Platform, "darwin-") && bundle.Mise != (remote.Artifact{}) {
		return r, errors.New("macOS mise is managed by Homebrew. Provision dk only and review dk setup --core on the target")
	}
	b, err := ReadBinding(p)
	if err != nil {
		return r, err
	}
	if !idPattern.MatchString(machine) || machine == b.Machine {
		return r, errors.New("choose one registered remote machine")
	}
	s, err := OpenSnapshot(ctx, p, b, "")
	if err != nil {
		return r, err
	}
	defer s.Close()
	c, err := Load(s)
	if err != nil {
		return r, err
	}
	client := remote.Client{Mise: platform.Lookup(p.Home, "mise"), Inventory: c.Mise.Bootstrap.Remote.Hosts}
	dest, ok := client.Inventory[machine]
	if !ok {
		return r, errors.New("unknown machine")
	}
	r.Revision, r.Bundle = s.Revision, bundle
	r.Change = Change{Schema: Schema, Action: "provision", Target: machine, Detail: bundle.Platform,
		PlanID: digestJSON([]any{"provision", Schema, b, s.Revision, machine, dest, bundle})}
	if !q.Yes {
		if err := client.CheckBundle(ctx, machine, bundle); err != nil {
			return r, err
		}
	}
	err = r.apply(q, func() error {
		if issue := controllerCheck(ctx, p, client.Mise); issue != "" {
			return errors.New(issue)
		}
		return client.Provision(ctx, machine, bundle)
	})
	return r, err
}

// Validate a single host before mixing it into an aggregate report. Errors
// before planning have a reason but intentionally lack installation details.
func validRemoteReport(r Report, code int, q Request) bool {
	if code != 0 && code != 2 || (code == 2) != (r.State == "partial") {
		return false
	}
	if r.PlanID == "" {
		return code == 2 && r.Reason != "" && len(r.Items) == 0
	}
	if len(r.PlanID) != 64 || q.PlanID != "" && r.PlanID != q.PlanID || q.Yes && r.State == "changes" {
		return false
	}
	if !q.matchesOptions(r) {
		return false
	}
	observed := r.State
	seen := map[string]bool{}
	for _, i := range r.Items {
		if seen[i.ID] || i.ID == "" {
			return false
		}
		seen[i.ID] = true
		switch i.State {
		case "ready", "found", "unknown", "unsupported", "not_found", "blocked", "failed", "pending":
		default:
			return false
		}
	}
	summarize(&r)
	return observed == r.State
}
