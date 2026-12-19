package environment

import (
	"context"
	"crypto/rand"

	"github.com/dokix2/dk/internal/resources"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

func (t *resourceTransaction) apply(ctx context.Context) error {
	if err := t.applyProviders(ctx); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for i := range t.result.Items {
			if row := &t.result.Items[i]; row.State == "pending" {
				row.hold("dependency_apply_failed")
			}
		}
		t.result.Reason = "dependency_apply_failed"
		t.result.State = "partial"
		return nil
	}
	for _, a := range t.actions {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		row := &t.result.Items[a.Index]
		if row.State != "pending" {
			continue
		}
		if err := t.applyOne(ctx, a); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			row.Reason = resourceReason(err)
			row.State = "failed"
			// Do not persist any more in-memory state after an uncertain write.
			for i := range t.result.Items {
				if t.result.Items[i].State == "pending" {
					t.result.Items[i].hold("previous_failure")
				}
			}
			return nil
		}
		if a.Recovery == "confirm" && row.Action != "confirm" {
			// The already-visible write is settled. A separate step for this
			// same row still has to perform the newly approved action.
			continue
		}
		row.State = "ready"
		if a.Next != nil {
			row.Version = a.Next.Link.Definition.Version
		}
	}
	return nil
}

// A prepare operation is a read-only check. Its output is a digest, not a
// process handle. Journal the exact two receipts before the atomic edit.
func (t *resourceTransaction) applyOne(ctx context.Context, a resourceStep) error {
	if a.Recovery == "forget" {
		o, err := t.observe(ctx, a.Previous, nil, "", "")
		if err != nil || o.Actual != "" {
			return ErrPlanChanged
		}
		return t.commit(a)
	}
	if a.Recovery == "confirm" || a.Recovery == "cancel" {
		p := t.state.Pending[a.ID]
		o, err := t.observe(ctx, a.Previous, p.Next, "", p.ID)
		if err != nil || o.Actual != stampOf(a.Next) {
			return managerError("recovery_required")
		}
		return t.commit(a)
	}
	root := ""
	if a.Next != nil {
		v := t.snapshots[a.Next.Source]
		if v == nil {
			return resources.ErrSource
		}
		root = v.Root
		if err := verifyResource(ctx, t.host.Paths, *a.Next); err != nil {
			return managerError("dependency_unavailable")
		}
	}
	change := digestJSON([]string{t.result.PlanID, a.ID, rand.Text()})
	request := wire.Request{Op: "prepare", Change: change, Root: root, Previous: linkOf(a.Previous), Desired: linkOf(a.Next)}
	out, err := t.manager.Call(ctx, request)
	if err != nil {
		return err
	}
	if !resources.ValidDigest(out.Prepared) {
		return resources.ErrContract
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	t.state.Pending[a.ID] = resources.Transition{ID: change, Plan: t.result.PlanID, ManagerDigest: digestJSON(t.release), Next: a.Next, Prepared: out.Prepared}
	if err = saveResources(t.host.Paths, t.state); err != nil {
		return resources.ErrState
	}
	request.Op, request.Prepared = "activate", out.Prepared
	if a.Next == nil {
		request.Op = "detach"
	}
	_, sendErr := t.manager.Call(ctx, request)
	// A lost success reply is not proof of failure, and a success reply is
	// not proof of ownership. Confirm only a visible matching fragment.
	if ctx.Err() != nil {
		return ctx.Err()
	}
	after, err := t.observe(ctx, a.Previous, a.Next, "", change)
	if err != nil {
		return managerError("recovery_required")
	}
	if after.Actual != stampOf(a.Next) {
		if after.Actual != stampOf(a.Previous) {
			return managerError("recovery_required")
		}
		if sendErr != nil {
			return sendErr
		}
		return managerError("write_unconfirmed")
	}
	t.result.Items[a.Index].Ready = after.Readiness
	return t.commit(a)
}

func (t *resourceTransaction) commit(a resourceStep) error {
	if a.Next != nil {
		t.state.Active[a.ID] = *a.Next
	} else {
		delete(t.state.Active, a.ID)
	}
	delete(t.state.Pending, a.ID)
	if err := saveResources(t.host.Paths, t.state); err != nil {
		return resources.ErrState
	}
	return nil
}
