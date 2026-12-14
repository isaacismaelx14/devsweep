// Package apply is the use case that reclaims space from a previously generated plan.
// Every candidate is re-verified from scratch, immediately before acting on it, with
// the same rules the scan used; the plan itself is never trusted.
package apply

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
)

// Sentinel errors an Executor wraps to signal a skip instead of a failure.
var (
	ErrToolMissing = errors.New("tool not installed")
	ErrLocked      = errors.New("locked by a running uv process")
	ErrNvmMissing  = errors.New("nvm not installed")
)

// Classifier re-classifies one path with the scan's rules. scan.Service satisfies it.
type Classifier interface {
	Classify(o scan.Options, kind cleanup.Kind, path string) (cleanup.Candidate, error)
}

// Executor performs the irreversible actions.
type Executor interface {
	// RemoveWorktree must use `git worktree remove` without --force.
	RemoveWorktree(mainRepo, path string) error
	RemoveNodeModules(path string) error
	CleanCache(c cleanup.CacheSpec) error
	// PrunePnpmStore runs `store prune` with r from home and returns pnpm's summary.
	PrunePnpmStore(r cleanup.PnpmRunner, home string) (string, error)
	// UninstallNode runs `nvm uninstall <version>` with NVM_DIR=nvmDir.
	UninstallNode(nvmDir, version string) error
}

// Status is the outcome of one candidate.
type Status string

const (
	WouldRemove Status = "would_remove"
	Removed     Status = "removed"
	Skipped     Status = "skipped"
	Failed      Status = "failed"
)

// Outcome is reported once per requested candidate.
type Outcome struct {
	ID     string
	Path   string
	Kind   cleanup.Kind
	Status Status
	Reason string
	// FreedBytes is the planned unique size for removed / would_remove, else 0.
	FreedBytes int64
	// Permission is true when the OS denied access.
	Permission bool
}

// Summary aggregates all outcomes.
type Summary struct {
	DryRun           bool
	Removed          int
	WouldRemove      int
	Skipped          int
	Failed           int
	PermissionDenied int
	FreedBytes       int64
}

// Reporter receives progress as it happens.
type Reporter interface {
	Start(total int)
	Candidate(o Outcome)
	Done(s Summary)
}

// Request selects candidates from a plan.
type Request struct {
	Plan    scan.Plan
	IDs     []string
	AllSafe bool
	// Execute is false for a dry run.
	Execute bool
	Home    string
	// NvmDir is $NVM_DIR, needed for nvm_node candidates.
	NvmDir string
	Now    func() time.Time
}

// Service wires the ports used by apply.
type Service struct {
	Classifier Classifier
	FS         scan.FileSystem
	Git        scan.Git
	Executor   Executor
	// Procs, when set, lets a cache whose cleanup waits on a lock (uv) be skipped at
	// once while its tool runs, instead of waiting for the lock timeout.
	Procs scan.ProcessLister
	// Pnpm re-checks, right before pruning, that a runner still owns a store.
	Pnpm scan.PnpmRunners
}

// Run handles every selected candidate and returns the summary.
func (s Service) Run(req Request, rep Reporter) Summary {
	unknown, selected := selectCandidates(req)
	sum := Summary{DryRun: !req.Execute}
	rep.Start(len(unknown) + len(selected))
	for _, id := range unknown {
		s.report(rep, &sum, Outcome{ID: id, Status: Skipped, Reason: "id not in plan"})
	}
	for _, c := range selected {
		s.report(rep, &sum, s.handle(req, c))
	}
	rep.Done(sum)
	return sum
}

func (s Service) report(rep Reporter, sum *Summary, o Outcome) {
	switch o.Status {
	case Removed:
		sum.Removed++
	case WouldRemove:
		sum.WouldRemove++
	case Skipped:
		sum.Skipped++
	case Failed:
		sum.Failed++
	}
	if o.Permission {
		sum.PermissionDenied++
	}
	sum.FreedBytes += o.FreedBytes
	rep.Candidate(o)
}

// selectCandidates resolves IDs (deduplicated) and orders candidates deepest first, so
// a nested node_modules is handled before the worktree that contains it.
func selectCandidates(req Request) (unknown []string, selected []cleanup.Candidate) {
	byID := make(map[string]cleanup.Candidate, len(req.Plan.Candidates))
	for _, c := range req.Plan.Candidates {
		if _, dup := byID[c.ID]; !dup {
			byID[c.ID] = c
		}
	}
	if req.AllSafe {
		for _, c := range req.Plan.Candidates {
			if c.Verdict == cleanup.Safe {
				selected = append(selected, c)
			}
		}
	} else {
		seen := map[string]bool{}
		for _, id := range req.IDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			if c, ok := byID[id]; ok {
				selected = append(selected, c)
			} else {
				unknown = append(unknown, id)
			}
		}
	}
	sort.SliceStable(selected, func(i, j int) bool {
		di, dj := strings.Count(selected[i].Path, "/"), strings.Count(selected[j].Path, "/")
		if di != dj {
			return di > dj
		}
		return selected[i].Path < selected[j].Path
	})
	return unknown, selected
}

func (s Service) handle(req Request, c cleanup.Candidate) Outcome {
	o := Outcome{ID: c.ID, Path: c.Path, Kind: c.Kind, Status: Skipped}
	if cleanup.NewID(c.Kind, c.Path) != c.ID {
		o.Reason = "plan entry tampered: id does not match kind and path"
		return o
	}
	if c.Verdict != cleanup.Safe {
		o.Reason = fmt.Sprintf("not safe in the plan (%s)", c.Verdict)
		return o
	}

	target, err := s.inspect(c)
	if err != nil {
		o.Reason, o.Permission = "cannot inspect path: "+err.Error(), errors.Is(err, fs.ErrPermission)
		return o
	}
	if err := cleanup.CheckRemovable(target, cleanup.GuardEnv{Roots: req.Plan.Roots, Home: req.Home, NvmDir: req.NvmDir}); err != nil {
		o.Reason = "guard: " + err.Error()
		return o
	}

	opts := scan.Options{Roots: req.Plan.Roots, Home: req.Home, NvmDir: req.NvmDir, Policy: req.Plan.Policy, Now: req.Now()}
	fresh, err := s.Classifier.Classify(opts, c.Kind, c.Path)
	if err != nil {
		o.Reason = "re-classification failed: " + err.Error()
		return o
	}
	if fresh.Verdict != cleanup.Safe {
		o.Reason = "no longer safe: " + fresh.Reason
		return o
	}
	o.Reason = fresh.Reason
	if busy := s.cacheBusy(c, req.Home); len(busy) > 0 {
		o.Reason = fmt.Sprintf("%s (pid %d %s)", ErrLocked, busy[0].PID, busy[0].Command)
		return o
	}

	if c.Kind == cleanup.KindPnpmStore {
		return s.pruneStore(req, c, fresh, o)
	}
	if c.Kind == cleanup.KindNvmNode {
		// nvm is a shell function sourced from nvm.sh; without it there is no safe way
		// to uninstall, so even a dry run reports the skip.
		if fi, err := s.FS.Lstat(filepath.Join(req.NvmDir, "nvm.sh")); err != nil || !fi.Mode().IsRegular() {
			o.Reason = ErrNvmMissing.Error()
			return o
		}
	}

	if !req.Execute {
		o.Status, o.FreedBytes = WouldRemove, c.Bytes
		return o
	}
	if err := s.execute(c, target, req.Home); err != nil {
		switch {
		case errors.Is(err, ErrToolMissing):
			o.Reason = ErrToolMissing.Error()
		case errors.Is(err, ErrLocked):
			o.Reason = ErrLocked.Error()
		case errors.Is(err, ErrNvmMissing):
			o.Reason = ErrNvmMissing.Error()
		default:
			o.Status, o.Reason, o.Permission = Failed, err.Error(), errors.Is(err, fs.ErrPermission)
		}
		return o
	}
	o.Status, o.FreedBytes = Removed, c.Bytes
	return o
}

// pruneStore prunes a pnpm store with the runner fresh classification chose, after
// asking that runner once more for its store path. Prune frees an unknown amount, so
// FreedBytes stays 0.
func (s Service) pruneStore(req Request, c, fresh cleanup.Candidate, o Outcome) Outcome {
	if fresh.Runner == nil {
		o.Reason = "no pnpm runner reports this store any more"
		return o
	}
	r := *fresh.Runner
	if s.Pnpm == nil {
		o.Reason = "pnpm runner discovery unavailable"
		return o
	}
	sp, err := s.Pnpm.StorePath(r, req.Home)
	if err != nil {
		o.Reason = "runner unavailable: " + err.Error()
		return o
	}
	if filepath.Clean(sp) != c.Path {
		o.Reason = fmt.Sprintf("%s now reports store path %s", r, sp)
		return o
	}
	argv := strings.Join(r.Argv("store", "prune"), " ")
	if !req.Execute {
		o.Status, o.Reason = WouldRemove, "would run "+argv+" from "+req.Home
		return o
	}
	summary, err := s.Executor.PrunePnpmStore(r, req.Home)
	if err != nil {
		switch {
		case errors.Is(err, ErrToolMissing):
			o.Reason = ErrToolMissing.Error()
		default:
			o.Status, o.Reason, o.Permission = Failed, err.Error(), errors.Is(err, fs.ErrPermission)
		}
		return o
	}
	if summary == "" {
		summary = "no output"
	}
	o.Status, o.Reason = Removed, argv+": "+summary
	return o
}

// cacheBusy lists running processes that hold the lock of a cache candidate. When
// processes cannot be listed it returns nothing and the tool's own lock timeout applies.
func (s Service) cacheBusy(c cleanup.Candidate, home string) []cleanup.Process {
	if s.Procs == nil || c.Kind != cleanup.KindCache {
		return nil
	}
	spec, ok := cacheSpec(c.Path, home)
	if !ok || !cleanup.CacheUsesLock(spec.Tool) {
		return nil
	}
	procs, err := s.Procs.List()
	if err != nil {
		return nil
	}
	return cleanup.CacheBusy(spec.Tool, procs)
}

func cacheSpec(path, home string) (cleanup.CacheSpec, bool) {
	for _, spec := range cleanup.KnownCaches(home) {
		if spec.Path == path {
			return spec, true
		}
	}
	return cleanup.CacheSpec{}, false
}

func (s Service) execute(c cleanup.Candidate, t cleanup.Target, home string) error {
	switch c.Kind {
	case cleanup.KindWorktree:
		return s.Executor.RemoveWorktree(t.MainRepo, c.Path)
	case cleanup.KindNodeModules:
		return s.Executor.RemoveNodeModules(c.Path)
	case cleanup.KindNvmNode:
		// The guard already proved the path is $NVM_DIR/versions/node/<version>.
		return s.Executor.UninstallNode(filepath.Dir(filepath.Dir(filepath.Dir(c.Path))), filepath.Base(c.Path))
	case cleanup.KindCache:
		if spec, ok := cacheSpec(c.Path, home); ok {
			return s.Executor.CleanCache(spec)
		}
	}
	return fmt.Errorf("no action for %s %s", c.Kind, c.Path)
}

// inspect gathers the live facts the pure guard needs. It never follows symlinks.
func (s Service) inspect(c cleanup.Candidate) (cleanup.Target, error) {
	t := cleanup.Target{Kind: c.Kind, Path: c.Path}
	if !filepath.IsAbs(c.Path) {
		return t, nil // the guard refuses it
	}
	fi, err := s.FS.Lstat(c.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return t, err
	}
	t.Exists = true
	t.IsSymlink = fi.Mode()&fs.ModeSymlink != 0
	t.IsDir = fi.IsDir()
	parent := filepath.Dir(c.Path)
	real, err := s.FS.RealPath(parent)
	t.SymlinkInParents = err != nil || real != parent

	if c.Kind != cleanup.KindWorktree || !t.IsDir || t.IsSymlink {
		return t, nil
	}
	gfi, err := s.FS.Lstat(filepath.Join(c.Path, ".git"))
	if err != nil || !gfi.Mode().IsRegular() {
		return t, nil
	}
	link, err := s.Git.ReadLink(c.Path)
	if err != nil || !link.GitDirExists || !link.Linked {
		return t, nil
	}
	t.LinkedWorktree = true
	md, err := s.Git.ReadMetadata(link.GitDir)
	if err != nil {
		return t, nil
	}
	t.BackLinkOK = s.canon(md.BackLink) == s.canon(link.GitFile)
	t.MainRepo = scan.MainRepoDir(md.CommonDir)
	return t, nil
}

func (s Service) canon(p string) string {
	if p == "" {
		return ""
	}
	if real, err := s.FS.RealPath(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}
