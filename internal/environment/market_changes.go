package environment

import (
	"context"
	"errors"
	"fmt"
	"os"
)

type marketPlan struct {
	Change
	Previous string
	Next     registration
}

func (c Catalog) plan(ctx context.Context, op, alias, from string) (marketPlan, error) {
	var change marketPlan
	before, err := c.registration(alias)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return change, err
	}
	if !exists && op != "add" {
		return change, fmt.Errorf("marketplace %s is not registered", alias)
	}
	next := before
	switch op {
	case "add":
		source, e := c.Providers.Resolve(from)
		if e != nil {
			return change, e
		}
		if exists && before.Source != source {
			return change, errors.New("marketplace alias already belongs to another source")
		}
		next = registration{Schema: Schema, Alias: alias, Source: source}
	case "update", "remove":
	default:
		return change, errors.New("unknown marketplace operation")
	}
	if op != "remove" {
		if op == "add" && exists {
			next = before
		} else {
			next.Index, err = c.Providers.Load(ctx, next.Source)
			if err != nil {
				return change, err
			}
			if err = checkReleases(before.Index, next.Index); err != nil {
				return change, err
			}
			next.Checksum = next.digest()
		}
		if next.Checksum == before.Checksum {
			op = "noop"
		}
	}
	change.Previous, change.Next = before.Checksum, next
	change.Change = Change{Schema: Schema, Action: op, Target: alias, Detail: fmt.Sprintf("%s  %d plugins  %s", next.Index.Name, len(next.Index.Plugins), next.Source),
		PlanID: digestJSON([]string{op, alias, before.Checksum, next.Checksum})}
	return change, nil
}

// Commit after checking the version observed before network access. Callers
// hold the environment lock only for this short, local operation.
func (c Catalog) commit(ctx context.Context, plan marketPlan) error {
	now, err := c.registration(plan.Target)
	if err != nil && !os.IsNotExist(err) || now.Checksum != plan.Previous {
		return errors.New("marketplace changed, preview again")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	path := marketPath(c.Paths, plan.Target)
	if plan.Action == "remove" {
		return os.Remove(path)
	}
	return writeMetadata(c.Paths.Config, path, plan.Next)
}

func (c Catalog) ChangeMarket(ctx context.Context, op, alias, from string, q Request) (Change, error) {
	plan, err := c.plan(ctx, op, alias, from)
	if err != nil {
		return Change{}, err
	}
	err = plan.apply(q, func() error {
		unlock, e := Lock(c.Paths)
		if e != nil {
			return e
		}
		defer unlock()
		return c.commit(ctx, plan)
	})
	return plan.Change, err
}

type RefreshReport struct {
	Schema  int      `json:"schema"`
	PlanID  string   `json:"plan_id"`
	Results []Change `json:"results"`
	Partial bool     `json:"partial"`
}

// RefreshAll does not install anything. A bad remote preserves that
// registration and never prevents another source from being checked.
func (c Catalog) RefreshAll(ctx context.Context, q Request) (RefreshReport, error) {
	report := RefreshReport{Schema: Schema, Results: []Change{}}
	names, err := marketAliases(c.Paths, "")
	if err != nil {
		return report, err
	}
	plans := make([]marketPlan, 0, len(names))
	for _, alias := range names {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		plan, e := c.plan(ctx, "update", alias, "")
		if e != nil {
			report.Partial = true
			plan.Change = Change{Schema: Schema, Target: alias, Action: "failed", Detail: e.Error()}
		}
		plans = append(plans, plan)
		report.Results = append(report.Results, plan.Change)
	}
	report.PlanID = digestJSON(report.Results)
	if q.PlanID != "" && (!q.Yes || q.PlanID != report.PlanID) {
		return report, fmt.Errorf("marketplace plans changed, preview again (%w)", ErrPlanChanged)
	}
	if !q.Yes || len(names) == 0 {
		return report, ctx.Err()
	}
	unlock, err := Lock(c.Paths)
	if err != nil {
		return report, err
	}
	defer unlock()
	for i, plan := range plans {
		if plan.Action != "update" {
			continue
		}
		if err := c.commit(ctx, plan); err != nil {
			report.Partial = true
			report.Results[i].Action, report.Results[i].Detail = "failed", err.Error()
		} else {
			report.Results[i].Applied = true
		}
	}
	return report, ctx.Err()
}
