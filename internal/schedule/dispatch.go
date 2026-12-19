package schedule

import (
	"context"
	"errors"
	"slices"
	"time"
)

// Dispatch is the OS entry point. It accepts no plugin name, input, time
// override or approval from the caller. It is not exposed as a public RPC.
func (s Service) Dispatch(ctx context.Context, id, generation string) error {
	if !ValidID(id) || !IsDigest(generation) {
		return ErrDenied
	}
	r, e := s.Store.Read(id)
	if e != nil {
		return e
	}
	if !r.authorized(generation) {
		return ErrDenied
	}
	unlock, e := s.Store.Lock(id, false)
	if e != nil {
		return e
	}
	defer unlock()
	r, e = s.Store.Read(id)
	if e != nil {
		return e
	}
	if !r.authorized(generation) {
		return ErrDenied
	}
	g := r.Grant
	now := s.now()
	if !due(*g, r.Last, now) {
		return nil
	}
	hold := func(code string) error {
		r.Last = &Attempt{At: now.Unix(), State: "held", Code: code}
		if err := s.save(&r); err != nil {
			return err
		}
		return ErrDenied
	}
	skip := func(code string) error {
		r.Last = &Attempt{At: now.Unix(), State: "ok", Code: code}
		return s.save(&r)
	}
	registrationFailure := func(err error) error {
		// No command has started at either checkpoint. Consume this slot,
		// then revalidate from scratch on the next ordinary OS trigger.
		if errors.Is(err, ErrProbeTimeout) && ctx.Err() == nil {
			return skip("registration_timeout_skipped")
		}
		if errors.Is(err, ErrOS) {
			return hold("registration_unverified")
		}
		return hold("registration_changed")
	}
	host, e := s.Executor.Identity()
	if e != nil || host != g.Host {
		return hold("host_changed")
	}
	if e = s.checkRegistration(ctx, r); e != nil {
		return registrationFailure(e)
	}
	call, e := s.Executor.Prepare(ctx, id)
	if errors.Is(e, ErrRunning) {
		// A different job may already hold this plugin's exclusive pin.
		return skip("busy_skipped")
	}
	if e != nil {
		return hold("preflight_failed")
	}
	if call.Failure != "" {
		return hold(call.Failure)
	}
	if call.Run == nil || call.Scope != g.Scope || hash(call.Job) != hash(g.Job) {
		return hold("scope_changed")
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	// Recheck after the plugin preflight. Mark a potentially irreversible
	// operation before sending it to the plugin, even if no response arrives.
	if e = s.checkRegistration(ctx, r); e != nil {
		return registrationFailure(e)
	}
	if before, err := s.Store.Read(id); err != nil || hash(before) != hash(r) {
		return ErrDenied
	}
	r.Last = &Attempt{At: now.Unix(), State: "running"}
	if e = s.save(&r); e != nil {
		return e
	}
	state, code, e := call.Run(ctx)
	if e != nil || !slices.Contains([]string{"ok", "partial", "unknown", "failed"}, state) {
		state, code = "unknown", "outcome_unknown"
	}
	if errors.Is(e, ErrRunning) {
		// Exclusive execution did not start. Do not retry within the same slot.
		state, code = "ok", "busy_skipped"
	}
	r.Last = &Attempt{At: now.Unix(), State: state, Code: code}
	if err := s.save(&r); err != nil {
		return err
	}
	if state != "ok" {
		return ErrDenied
	}
	return nil
}

func (s Service) checkRegistration(ctx context.Context, r Record) error {
	// Another tool can add a direct --scheduled invocation or duplicate the
	// registration after approval. Never let this invocation run alongside it.
	snap, e := s.Native.Inspect(ctx, false)
	if e != nil {
		return e
	}
	if len(snap.Issues) != 0 {
		return ErrConflict
	}
	matches := 0
	for _, reg := range snap.Registrations {
		if reg.Ref == "" && reg.Plugin == r.Grant.Job.Plugin {
			return ErrConflict
		}
		if reg.Ref == r.ID || reg.Label == Prefix+r.ID {
			if reg.Ref != r.ID || reg.Label != Prefix+r.ID || len(reg.Issues) != 0 {
				return ErrConflict
			}
			matches++
		}
	}
	if matches != 1 {
		return ErrConflict
	}
	obs, e := s.Backend.Probe(ctx, r.ID, r.Grant)
	if e != nil {
		return e
	}
	if !obs.Ready {
		return ErrConflict
	}
	return nil
}

func (r Record) authorized(generation string) bool {
	return r.Phase == Enabled && r.Grant != nil && r.Grant.Generation == generation && !r.Held()
}

// A delayed calendar wake-up outside the selected minute is skipped.
// Do not catch up unattended external actions after a long sleep or reboot.
func due(g Grant, last *Attempt, now time.Time) bool {
	after := g.Since
	if last != nil && last.At > after {
		after = last.At
	}
	if now.Unix() <= after {
		return false
	}
	if g.When.Every != "" {
		d, e := time.ParseDuration(g.When.Every)
		if e != nil || d < time.Minute {
			return false
		}
		period := int64(d / time.Second)
		elapsed := now.Unix() - after
		// launchd and systemd can jitter around a boundary. Never admit two
		// consecutive triggers in the same interval or a burst across a boundary.
		return (now.Unix()-g.Since)/period > (after-g.Since)/period && elapsed >= period-2
	}
	loc, e := g.When.Location()
	if e != nil {
		return false
	}
	t := now.In(loc)
	const minute = "2006-01-02 15:04"
	return slices.Contains(g.When.At, t.Format("15:04")) && time.Unix(after, 0).In(loc).Format(minute) < t.Format(minute)
}
