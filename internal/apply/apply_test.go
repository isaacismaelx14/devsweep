package apply

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/adapters/fsys"
	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
	"github.com/isaacismaelx14/devsweep/internal/testgit"
)

type fakeClassifier struct {
	verdicts map[string]cleanup.Verdict
	runners  map[string]*cleanup.PnpmRunner
	err      error
	calls    []string
	gotOpts  scan.Options
}

func (f *fakeClassifier) Classify(o scan.Options, kind cleanup.Kind, path string) (cleanup.Candidate, error) {
	f.calls = append(f.calls, path)
	f.gotOpts = o
	if f.err != nil {
		return cleanup.Candidate{}, f.err
	}
	v, ok := f.verdicts[path]
	if !ok {
		v = cleanup.Safe
	}
	return cleanup.Candidate{ID: cleanup.NewID(kind, path), Kind: kind, Path: path, Verdict: v, Reason: "fresh " + string(v), Runner: f.runners[path]}, nil
}

type fakeExecutor struct {
	calls []string
	err   error
}

func (f *fakeExecutor) RemoveWorktree(main, path string) error {
	f.calls = append(f.calls, "worktree "+main+" "+path)
	return f.err
}

func (f *fakeExecutor) RemoveNodeModules(path string) error {
	f.calls = append(f.calls, "node_modules "+path)
	return f.err
}

func (f *fakeExecutor) PrunePnpmStore(r cleanup.PnpmRunner, home string) (string, error) {
	f.calls = append(f.calls, "pnpm_store "+strings.Join(r.Argv("store", "prune"), " ")+" in "+home)
	if f.err != nil {
		return "", f.err
	}
	return "Removed 4528 files; Removed 123 packages", nil
}

func (f *fakeExecutor) UninstallNode(nvmDir, version string) error {
	f.calls = append(f.calls, "nvm_node "+nvmDir+" "+version)
	return f.err
}

func (f *fakeExecutor) CleanCache(c cleanup.CacheSpec) error {
	f.calls = append(f.calls, "cache "+c.Tool+" "+c.Path)
	return f.err
}

// fakeGit reports every directory as a healthy linked worktree of main.
type fakeGit struct {
	scan.Git
	main     string
	backLink string // overrides the back link when set
}

func (g fakeGit) ReadLink(dir string) (scan.WorktreeLink, error) {
	return scan.WorktreeLink{GitFile: filepath.Join(dir, ".git"), GitDir: "/meta/" + filepath.Base(dir), GitDirExists: true, Linked: true}, nil
}

func (g fakeGit) ReadMetadata(gitDir string) (scan.Metadata, error) {
	back := g.backLink
	if back == "" {
		back = filepath.Join(filepath.Dir(g.main), filepath.Base(gitDir), ".git")
	}
	return scan.Metadata{GitDir: gitDir, CommonDir: filepath.Join(g.main, ".git"), BackLink: back}, nil
}

type recorder struct {
	total    int
	outcomes []Outcome
	summary  *Summary
}

func (r *recorder) Start(total int)     { r.total = total }
func (r *recorder) Candidate(o Outcome) { r.outcomes = append(r.outcomes, o) }
func (r *recorder) Done(s Summary)      { r.summary = &s }

type fixture struct {
	nvmDir     string
	root, home string
	plan       scan.Plan
	cls        *fakeClassifier
	exec       *fakeExecutor
	svc        Service
}

func cand(kind cleanup.Kind, path string, v cleanup.Verdict, bytes int64) cleanup.Candidate {
	return cleanup.Candidate{ID: cleanup.NewID(kind, path), Kind: kind, Path: path, Verdict: v, Bytes: bytes}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := testgit.TempDir(t)
	home := testgit.TempDir(t)
	for _, d := range []string{"app/node_modules", "wt/node_modules", "kept/node_modules"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	testgit.WriteFile(t, filepath.Join(root, "wt", ".git"), "gitdir: /meta/wt\n")
	testgit.WriteFile(t, filepath.Join(home, ".cache", "uv", "x"), "x")
	f := &fixture{root: root, home: home, cls: &fakeClassifier{}, exec: &fakeExecutor{}}
	f.plan = scan.Plan{
		SchemaVersion: 1,
		Roots:         []string{root},
		Policy:        cleanup.Policy{MinIdle: 5 * cleanup.Day, RepoMinIdle: 14 * cleanup.Day},
		Candidates: []cleanup.Candidate{
			cand(cleanup.KindNodeModules, filepath.Join(root, "app/node_modules"), cleanup.Safe, 100),
			cand(cleanup.KindWorktree, filepath.Join(root, "wt"), cleanup.Safe, 1000),
			cand(cleanup.KindNodeModules, filepath.Join(root, "wt/node_modules"), cleanup.Safe, 10),
			cand(cleanup.KindNodeModules, filepath.Join(root, "kept/node_modules"), cleanup.Keep, 7),
			cand(cleanup.KindCache, filepath.Join(home, ".cache/uv"), cleanup.Safe, 50),
		},
	}
	f.svc = Service{
		Classifier: f.cls,
		FS:         fsys.OS{},
		Git:        fakeGit{main: filepath.Join(root, "app")},
		Executor:   f.exec,
	}
	return f
}

func (f *fixture) id(i int) string { return f.plan.Candidates[i].ID }

func (f *fixture) run(execute bool, ids ...string) *recorder {
	rec := &recorder{}
	f.svc.Run(Request{
		Plan: f.plan, IDs: ids, Execute: execute, Home: f.home, NvmDir: f.nvmDir,
		Now: func() time.Time { return time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC) },
	}, rec)
	return rec
}

func (r *recorder) only(t *testing.T) Outcome {
	t.Helper()
	if len(r.outcomes) != 1 {
		t.Fatalf("outcomes = %+v, want exactly one", r.outcomes)
	}
	return r.outcomes[0]
}

func TestDryRunReportsWouldRemoveAndExecutesNothing(t *testing.T) {
	f := newFixture(t)
	rec := f.run(false, f.id(0))
	o := rec.only(t)
	if o.Status != WouldRemove || o.FreedBytes != 100 || o.Reason != "fresh safe" {
		t.Fatalf("outcome = %+v", o)
	}
	if len(f.exec.calls) != 0 {
		t.Fatalf("dry run executed %v", f.exec.calls)
	}
	if rec.total != 1 || rec.summary == nil || rec.summary.WouldRemove != 1 || rec.summary.Removed != 0 || rec.summary.FreedBytes != 100 {
		t.Fatalf("total %d summary %+v", rec.total, rec.summary)
	}
}

func TestExecuteDispatchesPerKind(t *testing.T) {
	f := newFixture(t)
	rec := f.run(true, f.id(0), f.id(1), f.id(4))
	want := []string{
		"node_modules " + filepath.Join(f.root, "app/node_modules"),
		"cache uv " + filepath.Join(f.home, ".cache/uv"),
		"worktree " + filepath.Join(f.root, "app") + " " + filepath.Join(f.root, "wt"),
	}
	if strings.Join(f.exec.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v\nwant    %v", f.exec.calls, want)
	}
	if rec.summary.Removed != 3 || rec.summary.FreedBytes != 1150 {
		t.Fatalf("summary = %+v", rec.summary)
	}
}

func TestReclassifiesWithPlanPolicyRootsAndFreshClock(t *testing.T) {
	f := newFixture(t)
	f.run(false, f.id(0))
	o := f.cls.gotOpts
	if o.Policy != f.plan.Policy || o.Home != f.home || len(o.Roots) != 1 || o.Roots[0] != f.root || o.Now.IsZero() {
		t.Fatalf("classifier options = %+v", o)
	}
}

func TestSkips(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(*fixture) []string
		reason string
	}{
		{"unknown id", func(f *fixture) []string { return []string{"deadbeefdeadbeef"} }, "not in plan"},
		{"tampered id", func(f *fixture) []string {
			f.plan.Candidates[0].Path = filepath.Join(f.root, "kept/node_modules")
			return []string{f.id(0)}
		}, "tampered"},
		{"not safe in plan", func(f *fixture) []string { return []string{f.id(3)} }, "not safe in the plan"},
		{"no longer safe", func(f *fixture) []string {
			f.cls.verdicts = map[string]cleanup.Verdict{filepath.Join(f.root, "app/node_modules"): cleanup.Keep}
			return []string{f.id(0)}
		}, "no longer safe: fresh keep"},
		{"reclassification fails", func(f *fixture) []string {
			f.cls.err = errors.New("boom")
			return []string{f.id(0)}
		}, "boom"},
		{"path vanished", func(f *fixture) []string {
			_ = os.RemoveAll(filepath.Join(f.root, "app/node_modules"))
			return []string{f.id(0)}
		}, "no longer exists"},
		{"symlink swapped in", func(f *fixture) []string {
			p := filepath.Join(f.root, "app/node_modules")
			_ = os.RemoveAll(p)
			_ = os.Symlink(f.home, p)
			return []string{f.id(0)}
		}, "symlink"},
		{"parent swapped for symlink", func(f *fixture) []string {
			app := filepath.Join(f.root, "app")
			_ = os.Rename(app, filepath.Join(f.root, "app-real"))
			_ = os.Symlink(filepath.Join(f.root, "app-real"), app)
			return []string{f.id(0)}
		}, "parent directory is a symlink"},
		{"worktree back link changed", func(f *fixture) []string {
			f.svc.Git = fakeGit{main: filepath.Join(f.root, "app"), backLink: "/elsewhere/.git"}
			return []string{f.id(1)}
		}, "points back"},
		{"tool missing", func(f *fixture) []string {
			f.exec.err = fmt.Errorf("uv: %w", ErrToolMissing)
			return []string{f.id(4)}
		}, "tool not installed"},
		{"uv locked", func(f *fixture) []string {
			f.exec.err = fmt.Errorf("uv cache prune: %w", ErrLocked)
			return []string{f.id(4)}
		}, "locked by a running uv process"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			ids := tt.setup(f)
			rec := f.run(true, ids...)
			o := rec.only(t)
			if o.Status != Skipped || !strings.Contains(o.Reason, tt.reason) {
				t.Fatalf("outcome = %+v, want skipped mentioning %q", o, tt.reason)
			}
			if o.FreedBytes != 0 || rec.summary.Skipped != 1 || rec.summary.FreedBytes != 0 {
				t.Errorf("outcome %+v summary %+v", o, rec.summary)
			}
			if tt.reason != "tool not installed" && tt.reason != "locked by a running uv process" && len(f.exec.calls) != 0 {
				t.Errorf("executor must not run, got %v", f.exec.calls)
			}
		})
	}
}

func TestExecutionFailures(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		permission bool
	}{
		{"generic failure", errors.New("git worktree remove: fatal: contains modified files"), false},
		{"permission failure", &fs.PathError{Op: "unlinkat", Path: "/x", Err: fs.ErrPermission}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.exec.err = tt.err
			rec := f.run(true, f.id(0))
			o := rec.only(t)
			if o.Status != Failed || o.Permission != tt.permission || !strings.Contains(o.Reason, tt.err.Error()) {
				t.Fatalf("outcome = %+v", o)
			}
			if rec.summary.Failed != 1 || (rec.summary.PermissionDenied == 1) != tt.permission {
				t.Fatalf("summary = %+v", rec.summary)
			}
		})
	}
}

func TestAllSafeSelectsSafeCandidatesNestedFirst(t *testing.T) {
	f := newFixture(t)
	rec := &recorder{}
	f.svc.Run(Request{Plan: f.plan, AllSafe: true, Execute: false, Home: f.home, Now: time.Now}, rec)
	var paths []string
	for _, o := range rec.outcomes {
		paths = append(paths, strings.TrimPrefix(strings.TrimPrefix(o.Path, f.root), f.home))
	}
	// root and home are sibling temp dirs (…/001, …/002) at the same depth.
	want := []string{"/app/node_modules", "/wt/node_modules", "/.cache/uv", "/wt"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v (deepest first, keep excluded)", paths, want)
	}
	if rec.total != 4 {
		t.Fatalf("total = %d", rec.total)
	}
}

func TestDuplicateIDsAreHandledOnce(t *testing.T) {
	f := newFixture(t)
	rec := f.run(false, f.id(0), f.id(0))
	rec.only(t)
}

type fakeProcs struct {
	procs []cleanup.Process
	err   error
	calls int
}

func (f *fakeProcs) List() ([]cleanup.Process, error) {
	f.calls++
	return f.procs, f.err
}

func TestUVCacheSkippedImmediatelyWhileUVRuns(t *testing.T) {
	for _, cmd := range []string{"uv", "uvx"} {
		for _, execute := range []bool{false, true} {
			f := newFixture(t)
			f.svc.Procs = &fakeProcs{procs: []cleanup.Process{{PID: 77, Command: cmd}}}
			o := f.run(execute, f.id(4)).only(t)
			if o.Status != Skipped || !strings.Contains(o.Reason, "locked by a running uv process") || !strings.Contains(o.Reason, "77") {
				t.Fatalf("%s execute=%v: outcome = %+v", cmd, execute, o)
			}
			if len(f.exec.calls) != 0 {
				t.Fatalf("uv must not be invoked: %v", f.exec.calls)
			}
		}
	}
}

func TestUVCachePrunedWhenNoUVRuns(t *testing.T) {
	f := newFixture(t)
	procs := &fakeProcs{procs: []cleanup.Process{{PID: 1, Command: "uvicorn"}}}
	f.svc.Procs = procs
	if o := f.run(true, f.id(4)).only(t); o.Status != Removed {
		t.Fatalf("outcome = %+v", o)
	}
	if procs.calls != 1 || len(f.exec.calls) != 1 {
		t.Fatalf("procs calls %d, exec %v", procs.calls, f.exec.calls)
	}
}

func TestUVLockFallbackWhenProcessesUnknown(t *testing.T) {
	f := newFixture(t)
	f.svc.Procs = &fakeProcs{err: errors.New("lsof missing")}
	f.exec.err = fmt.Errorf("uv cache prune: %w", ErrLocked)
	o := f.run(true, f.id(4)).only(t)
	if o.Status != Skipped || o.Reason != ErrLocked.Error() || len(f.exec.calls) != 1 {
		t.Fatalf("outcome = %+v, exec %v", o, f.exec.calls)
	}
}

func TestProcessCheckOnlyForUV(t *testing.T) {
	f := newFixture(t)
	procs := &fakeProcs{procs: []cleanup.Process{{PID: 77, Command: "uv"}}}
	f.svc.Procs = procs
	if o := f.run(true, f.id(0)).only(t); o.Status != Removed || procs.calls != 0 {
		t.Fatalf("node_modules removal must not depend on uv: %+v (procs calls %d)", o, procs.calls)
	}
}

type fakeStorePaths struct {
	path  string
	err   error
	calls int
}

func (f *fakeStorePaths) Discover(string) ([]cleanup.PnpmRunner, []error) { return nil, nil }

func (f *fakeStorePaths) StorePath(cleanup.PnpmRunner, string) (string, error) {
	f.calls++
	return f.path, f.err
}

type storeFixture struct {
	*fixture
	store string
	paths *fakeStorePaths
}

func newStoreFixture(t *testing.T) *storeFixture {
	f := newFixture(t)
	store := filepath.Join(f.home, "Library", "pnpm", "store", "v10")
	testgit.WriteFile(t, filepath.Join(store, "files", "00", "x"), "x")
	f.plan.Candidates = []cleanup.Candidate{cand(cleanup.KindPnpmStore, store, cleanup.Safe, 0)}
	r := &cleanup.PnpmRunner{Exec: "/usr/local/bin/corepack", Version: "10.6.2", Corepack: true, StorePath: store}
	f.cls.runners = map[string]*cleanup.PnpmRunner{store: r}
	paths := &fakeStorePaths{path: store}
	f.svc.Pnpm = paths
	return &storeFixture{fixture: f, store: store, paths: paths}
}

func TestPnpmStorePrunedWithItsRunnerFromHome(t *testing.T) {
	f := newStoreFixture(t)
	rec := f.run(true, f.id(0))
	o := rec.only(t)
	if o.Status != Removed || o.FreedBytes != 0 || !strings.Contains(o.Reason, "Removed 123 packages") {
		t.Fatalf("outcome = %+v", o)
	}
	want := "pnpm_store /usr/local/bin/corepack pnpm@10.6.2 store prune in " + f.home
	if len(f.exec.calls) != 1 || f.exec.calls[0] != want {
		t.Fatalf("calls = %v, want %q", f.exec.calls, want)
	}
	if f.paths.calls != 1 {
		t.Fatalf("store path must be re-checked right before pruning, calls = %d", f.paths.calls)
	}
}

func TestPnpmStoreDryRunVerifiesButDoesNotPrune(t *testing.T) {
	f := newStoreFixture(t)
	o := f.run(false, f.id(0)).only(t)
	if o.Status != WouldRemove || o.FreedBytes != 0 || !strings.Contains(o.Reason, "would run /usr/local/bin/corepack pnpm@10.6.2 store prune") {
		t.Fatalf("outcome = %+v", o)
	}
	if len(f.exec.calls) != 0 || f.paths.calls != 1 {
		t.Fatalf("exec %v, store path calls %d", f.exec.calls, f.paths.calls)
	}
}

func TestPnpmStoreSkippedWhenRunnerNoLongerOwnsIt(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(*storeFixture)
		reason string
	}{
		{"store path moved", func(f *storeFixture) { f.paths.path = filepath.Join(filepath.Dir(f.store), "v11") }, "now reports store path"},
		{"runner broken", func(f *storeFixture) { f.paths.err = errors.New("Network access disabled") }, "Network access disabled"},
		{"no runner any more", func(f *storeFixture) { f.cls.runners = nil }, "no pnpm runner"},
		{"store root is not a version", func(f *storeFixture) {
			f.plan.Candidates = []cleanup.Candidate{cand(cleanup.KindPnpmStore, filepath.Dir(f.store), cleanup.Safe, 0)}
		}, "guard"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newStoreFixture(t)
			tt.setup(f)
			for _, execute := range []bool{false, true} {
				rec := f.run(execute, f.id(0))
				o := rec.only(t)
				if o.Status != Skipped || !strings.Contains(o.Reason, tt.reason) || rec.summary.Skipped != 1 {
					t.Fatalf("execute=%v: outcome = %+v, want skipped mentioning %q", execute, o, tt.reason)
				}
			}
			if len(f.exec.calls) != 0 {
				t.Fatalf("must not prune: %v", f.exec.calls)
			}
		})
	}
}

func newNvmFixture(t *testing.T) (*fixture, string) {
	f := newFixture(t)
	f.nvmDir = filepath.Join(f.home, ".nvm")
	version := filepath.Join(f.nvmDir, "versions", "node", "v20.19.4")
	testgit.WriteFile(t, filepath.Join(version, "bin", "node"), "n")
	testgit.WriteFile(t, filepath.Join(f.nvmDir, "nvm.sh"), "# nvm")
	f.plan.Candidates = []cleanup.Candidate{cand(cleanup.KindNvmNode, version, cleanup.Safe, 4096)}
	return f, version
}

func TestNvmNodeUninstalledWithNvm(t *testing.T) {
	f, _ := newNvmFixture(t)
	o := f.run(true, f.id(0)).only(t)
	if o.Status != Removed || o.FreedBytes != 4096 {
		t.Fatalf("outcome = %+v", o)
	}
	if want := "nvm_node " + f.nvmDir + " v20.19.4"; len(f.exec.calls) != 1 || f.exec.calls[0] != want {
		t.Fatalf("calls = %v, want %q", f.exec.calls, want)
	}
	if f.cls.gotOpts.NvmDir != f.nvmDir {
		t.Fatalf("re-classification must use NVM_DIR, got %q", f.cls.gotOpts.NvmDir)
	}
}

func TestNvmNodeDryRun(t *testing.T) {
	f, _ := newNvmFixture(t)
	if o := f.run(false, f.id(0)).only(t); o.Status != WouldRemove || o.FreedBytes != 4096 || len(f.exec.calls) != 0 {
		t.Fatalf("outcome = %+v, calls %v", o, f.exec.calls)
	}
}

func TestNvmNodeSkips(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(f *fixture, version string)
		reason string
	}{
		{"nvm.sh missing", func(f *fixture, _ string) { os.Remove(filepath.Join(f.nvmDir, "nvm.sh")) }, "nvm not installed"},
		{"NVM_DIR unknown", func(f *fixture, _ string) { f.nvmDir = "" }, "guard"},
		{"outside NVM_DIR", func(f *fixture, _ string) { f.nvmDir = filepath.Join(f.home, "other") }, "guard"},
		{"no longer safe", func(f *fixture, version string) {
			f.cls.verdicts = map[string]cleanup.Verdict{version: cleanup.Keep}
		}, "no longer safe"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, execute := range []bool{false, true} {
				f, version := newNvmFixture(t)
				tt.setup(f, version)
				o := f.run(execute, f.id(0)).only(t)
				if o.Status != Skipped || !strings.Contains(o.Reason, tt.reason) || len(f.exec.calls) != 0 {
					t.Fatalf("execute=%v: outcome = %+v, calls %v", execute, o, f.exec.calls)
				}
			}
		})
	}
}
