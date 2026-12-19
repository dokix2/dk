package environment

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/adapters/githubcli"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
)

// SelfReleaseSource has no control over the destination, approval or execution.
type SelfReleaseSource interface {
	Resolve(context.Context, string, string, string) (coretools.Distribution, error)
	Fetch(context.Context, string, int64, io.Writer) error
}

type SelfUpdateRequest struct {
	From, Version, SHA256, PlanID string
	Yes                           bool
}

type SelfUpdateReport struct {
	Schema         int                    `json:"schema"`
	Platform       string                 `json:"platform"`
	Path           string                 `json:"path"`
	CurrentVersion string                 `json:"current_version"`
	Current        string                 `json:"current_sha256"`
	Release        coretools.Distribution `json:"release"`
	Action         string                 `json:"action"`
	State          string                 `json:"state"`
	Schedules      []string               `json:"schedules,omitempty"`
	PlanID         string                 `json:"plan_id,omitempty"`
	Applied        bool                   `json:"applied"`
}

var ErrSelfUpdateInput = errors.New("use a trusted --from github:OWNER/REPO, an optional stable version and lowercase SHA-256, and pair --yes with --plan-id")
var errHostChanged = errors.New("run update-self from the installed dk, and reconnect after an upgrade")
var errAsset = errors.New("dk release failed source, version, size or SHA-256 verification")

type SelfUpdater struct {
	paths           config.Paths
	version, origin string
	source          SelfReleaseSource
	host            os.FileInfo
}

// Keep only the process-start identity. An open RPC connection must reconnect
// after another process replaces dk, even if the version text was reused.
func NewSelfUpdater(p config.Paths, version, origin string, source SelfReleaseSource) SelfUpdater {
	u := SelfUpdater{paths: p, version: version, origin: origin, source: source}
	if exe, err := os.Executable(); err == nil && exe == u.path() {
		u.host, _ = os.Lstat(exe)
	}
	return u
}

func (u SelfUpdater) path() string { return filepath.Join(u.paths.Home, ".local/bin/dk") }

func (u SelfUpdater) validate(q SelfUpdateRequest) (string, string, error) {
	from := q.From
	if from == "" {
		from = u.origin
	}
	repo, ok := githubcli.Repository(from)
	if !ok || q.Yes != (q.PlanID != "") || q.Yes && !validSHA256(q.PlanID) || q.SHA256 != "" && !validSHA256(q.SHA256) {
		return "", "", ErrSelfUpdateInput
	}
	if u.origin != "" && !strings.EqualFold(u.origin, "github:"+repo) {
		return "", "", errors.New("release source differs from this build, review a trusted replacement with install-self")
	}
	target := strings.TrimPrefix(q.Version, "v")
	if q.Version != "" && !coretools.Version(target) {
		return "", "", ErrSelfUpdateInput
	}
	if u.version != "dev" && !coretools.Version(strings.TrimPrefix(u.version, "v")) {
		return "", "", errors.New("unknown installed version, review a trusted replacement with install-self")
	}
	return "github:" + repo, target, nil
}

func (u SelfUpdater) installed(identity *debug.BuildInfo) (fileStamp, error) {
	st, err := os.Lstat(u.path())
	if err != nil || u.host == nil || !os.SameFile(u.host, st) || st.Size() != u.host.Size() || !st.ModTime().Equal(u.host.ModTime()) {
		return fileStamp{}, errHostChanged
	}
	inv := coretools.Native.Discover(u.paths.Home, u.paths.Data, "dk")
	if inv.Reason != "" && inv.Reason != "not_on_path" {
		return fileStamp{}, errors.New("unsafe or conflicting dk installation, review dk inspect bootstrap")
	}
	dir, err := fileParent(u.paths.Home, u.path(), false)
	if err != nil {
		return fileStamp{}, err
	}
	defer dir.Close()
	s, err := selfAt(dir, "dk", identity)
	if err != nil || s.Hash == "" {
		return fileStamp{}, errHostChanged
	}
	return s, nil
}

func (u SelfUpdater) Run(ctx context.Context, q SelfUpdateRequest) (SelfUpdateReport, error) {
	var zero SelfUpdateReport
	from, version, err := u.validate(q)
	if err != nil {
		return zero, err
	}
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	identity, ok := debug.ReadBuildInfo()
	if !ok || u.source == nil {
		return zero, errHostChanged
	}
	before, err := u.installed(identity)
	if err != nil {
		return zero, err
	}
	name := "dk-" + Platform
	rel, err := u.source.Resolve(ctx, from, version, name)
	if err != nil {
		return zero, err
	}
	if rel.Source != from || rel.Name != name || rel.ReleaseID <= 0 || rel.AssetID <= 0 || rel.Size < 1 || rel.Size > maxDKSize ||
		!validSHA256(rel.SHA256) || q.SHA256 != "" && q.SHA256 != rel.SHA256 ||
		!coretools.Version(rel.Version) || version != "" && version != rel.Version {
		return zero, errAsset
	}

	r := SelfUpdateReport{Schema: Schema, Platform: Platform, Path: u.path(), CurrentVersion: u.version, Current: before.Hash, Release: rel, Action: "replace", State: "changes"}
	current := strings.TrimPrefix(u.version, "v")
	switch {
	case before.Hash == rel.SHA256:
		if current != rel.Version || rel.Size != u.host.Size() {
			return zero, errAsset
		}
		r.Action, r.State = "noop", "ok"
	case current != "dev" && coretools.Compare(rel.Version, current) <= 0:
		return zero, errors.New("refusing an older or replaced release, review a trusted replacement with install-self")
	default:
		r.Schedules, err = activeScheduleIDs(u.paths)
		if err != nil {
			return zero, err
		}
		if len(r.Schedules) > 0 {
			if q.Yes {
				return zero, ErrPlanChanged
			}
			slices.Sort(r.Schedules)
			r.Action, r.State = "hold", "blocked"
			return r, ctx.Err()
		}
	}
	// Pin the requested selector as well as the resolved release so switching
	// from latest to an explicit tag requires a new preview.
	r.PlanID = digestJSON([]any{"update-self-v1", r, before.Identity, u.paths, version, q.SHA256})
	if !q.Yes {
		return r, ctx.Err()
	}
	if r.PlanID != q.PlanID {
		return zero, ErrPlanChanged
	}
	if r.Action == "noop" {
		return r, ctx.Err()
	}
	if err = u.apply(ctx, r, identity, before); err != nil {
		return zero, err
	}
	r.State, r.Applied = "ok", true
	return r, nil
}

type assetWriter struct {
	dst  io.Writer
	left int64
}

func (w *assetWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.left {
		w.left = -1
		return 0, errAsset
	}
	n, err := w.dst.Write(p)
	w.left -= int64(n)
	return n, err
}

func (u SelfUpdater) apply(ctx context.Context, r SelfUpdateReport, identity *debug.BuildInfo, before fileStamp) error {
	// Fetch without the installation lock. Only a verified, bounded payload
	// reaches publishSelf. An unlinked temporary file never survives an exit.
	src, err := os.CreateTemp("", "dk-release-*")
	if err != nil {
		return err
	}
	defer src.Close()
	if err = os.Remove(src.Name()); err != nil {
		return err
	}
	sum := sha256.New()
	w := assetWriter{io.MultiWriter(src, sum), r.Release.Size}
	fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	err = u.source.Fetch(fetchCtx, r.Release.Source, r.Release.AssetID, &w)
	if err == nil {
		err = fetchCtx.Err()
	}
	cancel()
	if err != nil {
		return err
	}
	if w.left != 0 || fmt.Sprintf("%x", sum.Sum(nil)) != r.Release.SHA256 {
		return errAsset
	}

	unlock, err := Lock(u.paths)
	if err != nil {
		return err
	}
	defer unlock()
	if actual, e := u.installed(identity); e != nil || actual != before {
		return ErrPlanChanged
	}
	if jobs, e := activeScheduleIDs(u.paths); e != nil || len(jobs) > 0 {
		return ErrPlanChanged
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return publishSelf(ctx, u.paths.Home, src, identity, before, SelfReport{Path: r.Path, Target: r.Release.SHA256, Version: r.Release.Version})
}
