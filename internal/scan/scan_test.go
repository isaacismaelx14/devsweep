package scan_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/adapters/fsys"
	"github.com/isaacismaelx14/devsweep/internal/adapters/gitrepo"
	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
	"github.com/isaacismaelx14/devsweep/internal/testgit"
)

type fakeProcs struct {
	procs []cleanup.Process
	err   error
}

func (f fakeProcs) List() ([]cleanup.Process, error) { return f.procs, f.err }

func service(p scan.ProcessLister) scan.Service {
	return scan.Service{
		FS:       fsys.OS{},
		Git:      gitrepo.Repo{BaseEnv: testgit.Env()},
		Procs:    p,
		NewSizer: func() scan.Sizer { return fsys.NewSizer() },
	}
}

// later returns a clock far enough ahead that everything created now is idle
// for worktrees (3 days) but not for main repos (14 days).
func later(d int) time.Time { return time.Now().Add(time.Duration(d) * cleanup.Day) }

func run(t *testing.T, svc scan.Service, now time.Time, roots ...string) scan.Plan {
	t.Helper()
	home := testgit.TempDir(t)
	return svc.Run(scan.Options{Roots: roots, Home: home, Policy: cleanup.DefaultPolicy(), Now: now})
}

func find(t *testing.T, p scan.Plan, kind cleanup.Kind, path string) cleanup.Candidate {
	t.Helper()
	for _, c := range p.Candidates {
		if c.Kind == kind && c.Path == path {
			return c
		}
	}
	t.Fatalf("no %s candidate at %s; candidates: %s", kind, path, describe(p))
	return cleanup.Candidate{}
}

func absent(t *testing.T, p scan.Plan, path string) {
	t.Helper()
	for _, c := range p.Candidates {
		if c.Path == path {
			t.Fatalf("%s must not be a candidate, got %+v", path, c)
		}
	}
}

func describe(p scan.Plan) string {
	var b strings.Builder
	for _, c := range p.Candidates {
		b.WriteString("\n  " + string(c.Verdict) + " " + string(c.Kind) + " " + c.Path + " (" + c.Reason + ")")
	}
	return b.String()
}

func evidence(t *testing.T, c cleanup.Candidate, substr string) {
	t.Helper()
	for _, e := range c.Evidence {
		if strings.Contains(e, substr) {
			return
		}
	}
	t.Errorf("%s evidence %q lacks %q", c.Path, c.Evidence, substr)
}

func layout(t *testing.T) (root, main, wt string) {
	t.Helper()
	root = testgit.TempDir(t)
	main = filepath.Join(root, "app")
	wt = filepath.Join(root, "app-feature")
	testgit.InitRepo(t, main)
	testgit.AddWorktree(t, main, wt, "feature")
	return root, main, wt
}

func TestIdleCleanWorktreeIsSafeAndMainRepoIsNeverACandidate(t *testing.T) {
	root, main, wt := layout(t)
	p := run(t, service(fakeProcs{}), later(10), root)

	c := find(t, p, cleanup.KindWorktree, wt)
	if c.Verdict != cleanup.Safe {
		t.Fatalf("verdict = %s (%s)", c.Verdict, c.Reason)
	}
	if c.ID != cleanup.NewID(cleanup.KindWorktree, wt) || c.Bytes <= 0 {
		t.Errorf("id/bytes = %s/%d", c.ID, c.Bytes)
	}
	absent(t, p, main)
	if p.SchemaVersion != 1 || p.Totals.ReclaimableBytes != c.Bytes {
		t.Errorf("plan header = %d, totals = %+v", p.SchemaVersion, p.Totals)
	}
}

func TestRecentWorktreeIsKept(t *testing.T) {
	root, _, wt := layout(t)
	p := run(t, service(fakeProcs{}), time.Now(), root)
	if c := find(t, p, cleanup.KindWorktree, wt); c.Verdict != cleanup.Keep {
		t.Fatalf("verdict = %s (%s)", c.Verdict, c.Reason)
	}
}

func TestDirtyWorktreeKeptButItsNodeModulesMayBeSafe(t *testing.T) {
	root, _, wt := layout(t)
	testgit.WriteFile(t, filepath.Join(wt, "README"), "wip\n")
	nm := filepath.Join(wt, "node_modules")
	testgit.WriteFile(t, filepath.Join(nm, "pkg", "index.js"), strings.Repeat("x", 100_000))

	p := run(t, service(fakeProcs{}), later(10), root)
	w := find(t, p, cleanup.KindWorktree, wt)
	if w.Verdict != cleanup.Keep {
		t.Fatalf("worktree verdict = %s", w.Verdict)
	}
	n := find(t, p, cleanup.KindNodeModules, nm)
	if n.Verdict != cleanup.Safe {
		t.Fatalf("node_modules verdict = %s (%s)", n.Verdict, n.Reason)
	}
	if n.Bytes < 100_000 || w.Bytes >= n.Bytes {
		t.Errorf("worktree bytes %d must exclude nested node_modules %d", w.Bytes, n.Bytes)
	}
}

func TestLockedWorktreeIsKept(t *testing.T) {
	root, main, wt := layout(t)
	testgit.Run(t, main, "worktree", "lock", "--reason", "external disk", wt)
	p := run(t, service(fakeProcs{}), later(10), root)
	c := find(t, p, cleanup.KindWorktree, wt)
	if c.Verdict != cleanup.Keep {
		t.Fatalf("verdict = %s", c.Verdict)
	}
	evidence(t, c, "external disk")
}

func TestWorktreeInUseIsKept(t *testing.T) {
	root, _, wt := layout(t)
	procs := fakeProcs{procs: []cleanup.Process{{PID: 9, Command: "node", Cwd: filepath.Join(wt, "src")}}}
	p := run(t, service(procs), later(10), root)
	c := find(t, p, cleanup.KindWorktree, wt)
	if c.Verdict != cleanup.Keep {
		t.Fatalf("verdict = %s", c.Verdict)
	}
	evidence(t, c, "pid 9")
}

func TestProcessListingFailureDowngradesSafeAndIsReported(t *testing.T) {
	root, _, wt := layout(t)
	p := run(t, service(fakeProcs{err: errors.New("lsof missing")}), later(10), root)
	if c := find(t, p, cleanup.KindWorktree, wt); c.Verdict != cleanup.NeedsReview {
		t.Fatalf("verdict = %s", c.Verdict)
	}
	if len(p.Errors) != 1 || !strings.Contains(p.Errors[0].Message, "lsof missing") {
		t.Fatalf("errors = %+v", p.Errors)
	}
	if p.HasPermissionErrors() {
		t.Error("lsof failure is not a permission error")
	}
}

func TestSameBasenameWorktreesAreClassifiedIndependently(t *testing.T) {
	root := testgit.TempDir(t)
	main := filepath.Join(root, "app")
	testgit.InitRepo(t, main)
	a := filepath.Join(root, "x", "feature")
	b := filepath.Join(root, "y", "feature")
	testgit.AddWorktree(t, main, a, "fa")
	testgit.AddWorktree(t, main, b, "fb")
	testgit.WriteFile(t, filepath.Join(a, "README"), "dirty\n")

	p := run(t, service(fakeProcs{}), later(10), root)
	if c := find(t, p, cleanup.KindWorktree, a); c.Verdict != cleanup.Keep {
		t.Errorf("dirty a = %s", c.Verdict)
	}
	if c := find(t, p, cleanup.KindWorktree, b); c.Verdict != cleanup.Safe {
		t.Errorf("clean b = %s (%s)", c.Verdict, c.Reason)
	}
}

func TestMovedMainRepoBreaksWorktreeLinkAndRecoversByContent(t *testing.T) {
	root, main, wt := layout(t)
	moved := filepath.Join(root, "app-moved")
	if err := os.Rename(main, moved); err != nil {
		t.Fatal(err)
	}
	p := run(t, service(fakeProcs{}), later(10), root)
	c := find(t, p, cleanup.KindWorktree, wt)
	if c.Verdict != cleanup.NeedsReview {
		t.Fatalf("verdict = %s", c.Verdict)
	}
	evidence(t, c, "does not exist")
	evidence(t, c, "git -C "+moved+" worktree repair "+wt)
	evidence(t, c, filepath.Join(moved, ".git", "worktrees", "app-feature")+" was verified")
	evidence(t, c, "working tree clean")
}

func TestMovedWorktreeIsBackLinkMismatchWithoutDuplicate(t *testing.T) {
	root, main, wt := layout(t)
	moved := filepath.Join(root, "feature-moved")
	if err := os.Rename(wt, moved); err != nil {
		t.Fatal(err)
	}
	p := run(t, service(fakeProcs{}), later(10), root)
	c := find(t, p, cleanup.KindWorktree, moved)
	if c.Verdict != cleanup.NeedsReview {
		t.Fatalf("verdict = %s", c.Verdict)
	}
	evidence(t, c, "registers "+filepath.Join(wt, ".git"))
	evidence(t, c, "git -C "+main+" worktree repair "+moved)
	absent(t, p, wt)
}

func TestDeletedWorktreeStillRegisteredNeedsReview(t *testing.T) {
	root, main, wt := layout(t)
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	p := run(t, service(fakeProcs{}), later(10), root)
	c := find(t, p, cleanup.KindWorktree, wt)
	if c.Verdict != cleanup.NeedsReview || c.Bytes != 0 {
		t.Fatalf("verdict/bytes = %s/%d", c.Verdict, c.Bytes)
	}
	evidence(t, c, "git -C "+main+" worktree prune")
}

func TestMainRepoNodeModulesUseFourteenDayRuleAndSkipNestedWorktrees(t *testing.T) {
	root := testgit.TempDir(t)
	main := filepath.Join(root, "app")
	testgit.InitRepo(t, main)
	testgit.WriteFile(t, filepath.Join(main, ".gitignore"), "node_modules/\n.claude/\n")
	testgit.Run(t, main, "add", ".gitignore")
	testgit.Run(t, main, "commit", "-q", "-m", "ignore")
	nested := filepath.Join(main, ".claude", "worktrees", "agent-1")
	testgit.AddWorktree(t, main, nested, "agent-1")
	mainNM := filepath.Join(main, "packages", "web", "node_modules")
	testgit.WriteFile(t, filepath.Join(mainNM, "a.js"), "a")
	nestedNM := filepath.Join(nested, "node_modules")
	testgit.WriteFile(t, filepath.Join(nestedNM, "b.js"), "b")

	p10 := run(t, service(fakeProcs{}), later(10), root)
	if c := find(t, p10, cleanup.KindNodeModules, mainNM); c.Verdict != cleanup.Keep {
		t.Errorf("main node_modules at 10 days = %s", c.Verdict)
	}
	if c := find(t, p10, cleanup.KindWorktree, nested); c.Verdict != cleanup.Safe {
		t.Errorf("nested worktree = %s (%s)", c.Verdict, c.Reason)
	}
	n := find(t, p10, cleanup.KindNodeModules, nestedNM)
	evidence(t, n, "owner worktree: "+nested)

	p20 := run(t, service(fakeProcs{}), later(20), root)
	if c := find(t, p20, cleanup.KindNodeModules, mainNM); c.Verdict != cleanup.Safe {
		t.Errorf("main node_modules at 20 days = %s (%s)", c.Verdict, c.Reason)
	}
	absent(t, p20, main)
}

func TestActivityIsReadBeforeStatus(t *testing.T) {
	root, _, wt := layout(t)
	rec := &recordingGit{Git: gitrepo.Repo{BaseEnv: testgit.Env()}}
	svc := service(fakeProcs{})
	svc.Git = rec
	run(t, svc, later(10), root)

	meta, status := -1, -1
	for i, call := range rec.calls {
		if call == "status:"+wt && status < 0 {
			status = i
		}
		if strings.HasPrefix(call, "metadata:") && strings.HasSuffix(call, "app-feature") && meta < 0 {
			meta = i
		}
	}
	if meta < 0 || status < 0 || meta > status {
		t.Fatalf("metadata must be read before status; calls = %v", rec.calls)
	}
}

type recordingGit struct {
	scan.Git
	mu    sync.Mutex
	calls []string
}

func (r *recordingGit) record(call string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
}

func (r *recordingGit) ReadMetadata(gitDir string) (scan.Metadata, error) {
	r.record("metadata:" + gitDir)
	return r.Git.ReadMetadata(gitDir)
}

func (r *recordingGit) Status(workTree, gitDir string) (scan.GitStatus, error) {
	r.record("status:" + workTree)
	return r.Git.Status(workTree, gitDir)
}

func TestHardlinkedBytesGoToKeptCandidatesFirst(t *testing.T) {
	root := testgit.TempDir(t)
	main := filepath.Join(root, "app")
	testgit.InitRepo(t, main)
	busy, idle := filepath.Join(root, "busy"), filepath.Join(root, "idle")
	testgit.AddWorktree(t, main, busy, "busy")
	testgit.AddWorktree(t, main, idle, "idle")
	big := filepath.Join(busy, "node_modules", "big.bin")
	testgit.WriteFile(t, big, strings.Repeat("z", 1_000_000))
	if err := os.MkdirAll(filepath.Join(idle, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(big, filepath.Join(idle, "node_modules", "big.bin")); err != nil {
		t.Fatal(err)
	}
	procs := fakeProcs{procs: []cleanup.Process{{PID: 1, Command: "vite", Cwd: busy}}}
	p := run(t, service(procs), later(10), root)

	idleNM := find(t, p, cleanup.KindNodeModules, filepath.Join(idle, "node_modules"))
	if idleNM.Verdict != cleanup.Safe || idleNM.Bytes >= 1_000_000 {
		t.Fatalf("idle node_modules = %s %d bytes; shared inode must be attributed to the kept one", idleNM.Verdict, idleNM.Bytes)
	}
	evidence(t, idleNM, "1 hardlinked files")
	evidence(t, idleNM, "APFS")
	if find(t, p, cleanup.KindNodeModules, filepath.Join(busy, "node_modules")).Bytes < 1_000_000 {
		t.Fatal("kept node_modules should own the shared bytes")
	}
}

func TestWalkSkipsSymlinksTrashAndHomeLibraryButReportsCaches(t *testing.T) {
	home := testgit.TempDir(t)
	elsewhere := testgit.TempDir(t)
	testgit.WriteFile(t, filepath.Join(elsewhere, "proj", "node_modules", "x.js"), "x")
	if err := os.Symlink(filepath.Join(elsewhere, "proj"), filepath.Join(home, "linked")); err != nil {
		t.Fatal(err)
	}
	testgit.WriteFile(t, filepath.Join(home, ".Trash", "old", "node_modules", "x.js"), "x")
	testgit.WriteFile(t, filepath.Join(home, "Library", "App", "node_modules", "x.js"), "x")
	testgit.WriteFile(t, filepath.Join(home, ".npm", "_cacache", "index"), "i")
	testgit.WriteFile(t, filepath.Join(home, ".cache", "uv", "wheels", "w"), "w")
	testgit.WriteFile(t, filepath.Join(home, ".bun", "install", "cache", "pkg", "node_modules", "y.js"), "y")
	testgit.WriteFile(t, filepath.Join(home, "Library", "Caches", "Homebrew", "f"), "f")

	p := service(fakeProcs{}).Run(scan.Options{Roots: []string{home}, Home: home, Policy: cleanup.DefaultPolicy(), Now: later(30)})
	for _, c := range p.Candidates {
		if c.Kind != cleanup.KindCache {
			t.Errorf("unexpected candidate %s %s", c.Kind, c.Path)
		}
	}
	for _, path := range []string{".npm/_cacache", ".cache/uv", ".bun/install/cache", "Library/Caches/Homebrew"} {
		c := find(t, p, cleanup.KindCache, filepath.Join(home, path))
		if c.Verdict != cleanup.Safe {
			t.Errorf("%s = %s", path, c.Verdict)
		}
	}
	evidence(t, find(t, p, cleanup.KindCache, filepath.Join(home, ".cache/uv")), "uvx")
	absent(t, p, filepath.Join(home, "Library/pnpm/store"))
}

func TestPermissionDeniedIsRecordedAndScanContinues(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	root, _, wt := layout(t)
	denied := filepath.Join(root, "secret")
	if err := os.Mkdir(denied, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(denied, 0o755) })

	p := run(t, service(fakeProcs{}), later(10), root)
	find(t, p, cleanup.KindWorktree, wt)
	if !p.HasPermissionErrors() || p.Errors[0].Path != denied || p.Errors[0].Kind != scan.ErrPermission {
		t.Fatalf("errors = %+v", p.Errors)
	}
}

func TestMissingRootIsReportedNotFatal(t *testing.T) {
	missing := filepath.Join(testgit.TempDir(t), "nope")
	p := run(t, service(fakeProcs{}), later(10), missing)
	if len(p.Errors) != 1 || p.Errors[0].Kind != scan.ErrNotFound {
		t.Fatalf("errors = %+v", p.Errors)
	}
}

func TestSubmoduleIsTreatedAsRepoNotWorktree(t *testing.T) {
	root := testgit.TempDir(t)
	main := filepath.Join(root, "app")
	testgit.InitRepo(t, main)
	if err := os.MkdirAll(filepath.Join(main, ".git", "modules", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	testgit.WriteFile(t, filepath.Join(main, "lib", ".git"), "gitdir: ../.git/modules/lib\n")
	nm := filepath.Join(main, "lib", "node_modules")
	testgit.WriteFile(t, filepath.Join(nm, "x.js"), "x")

	p := run(t, service(fakeProcs{}), later(20), root)
	absent(t, p, filepath.Join(main, "lib"))
	evidence(t, find(t, p, cleanup.KindNodeModules, nm), "owner repo")
}

func TestCandidatesAreSortedByPath(t *testing.T) {
	root, _, _ := layout(t)
	for _, d := range []string{"b", "a", "c"} {
		testgit.WriteFile(t, filepath.Join(root, d, "node_modules", "x.js"), "x")
	}
	p := run(t, service(fakeProcs{}), later(10), root)
	for i := 1; i < len(p.Candidates); i++ {
		if p.Candidates[i-1].Path > p.Candidates[i].Path {
			t.Fatalf("not sorted: %s", describe(p))
		}
	}
}

func TestClassifyAgreesWithScanForEveryCandidate(t *testing.T) {
	root := testgit.TempDir(t)
	home := testgit.TempDir(t)
	main := filepath.Join(root, "app")
	testgit.InitRepo(t, main)
	testgit.WriteFile(t, filepath.Join(main, ".gitignore"), "node_modules/\n.claude/\n")
	testgit.Run(t, main, "add", ".gitignore")
	testgit.Run(t, main, "commit", "-q", "-m", "ignore")
	clean := filepath.Join(root, "clean")
	dirty := filepath.Join(root, "dirty")
	locked := filepath.Join(root, "locked")
	nested := filepath.Join(main, ".claude", "worktrees", "agent")
	for i, wt := range []string{clean, dirty, locked, nested} {
		testgit.AddWorktree(t, main, wt, "b"+string(rune('a'+i)))
		testgit.WriteFile(t, filepath.Join(wt, "node_modules", "x.js"), "x")
	}
	testgit.WriteFile(t, filepath.Join(dirty, "README"), "wip\n")
	testgit.Run(t, main, "worktree", "lock", locked)
	testgit.WriteFile(t, filepath.Join(main, "web", "node_modules", "x.js"), "x")
	testgit.WriteFile(t, filepath.Join(root, "plain", "node_modules", "x.js"), "x")
	testgit.WriteFile(t, filepath.Join(home, ".npm", "_cacache", "i"), "i")
	moved := filepath.Join(root, "moved-main")
	other := filepath.Join(root, "other")
	testgit.InitRepo(t, other)
	broken := filepath.Join(root, "broken")
	testgit.AddWorktree(t, other, broken, "broken")
	if err := os.Rename(other, moved); err != nil {
		t.Fatal(err)
	}
	busy := fakeProcs{procs: []cleanup.Process{{PID: 3, Command: "zsh", Cwd: filepath.Join(main, "web")}}}

	for _, days := range []int{1, 10, 20} {
		opts := scan.Options{Roots: []string{root}, Home: home, Policy: cleanup.DefaultPolicy(), Now: later(days)}
		svc := service(busy)
		plan := svc.Run(opts)
		checked := 0
		for _, c := range plan.Candidates {
			if _, err := os.Lstat(c.Path); err != nil {
				continue // registered-but-missing worktrees have nothing to classify
			}
			got, err := svc.Classify(opts, c.Kind, c.Path)
			if err != nil {
				t.Fatalf("day %d: classify %s %s: %v", days, c.Kind, c.Path, err)
			}
			if got.ID != c.ID || got.Verdict != c.Verdict || got.Reason != c.Reason {
				t.Errorf("day %d: %s %s: classify = %s %q, scan = %s %q",
					days, c.Kind, c.Path, got.Verdict, got.Reason, c.Verdict, c.Reason)
			}
			checked++
		}
		if checked < 12 {
			t.Fatalf("day %d: only %d candidates checked:%s", days, checked, describe(plan))
		}
	}
}

func TestClassifyRejectsPathsScanWouldNotReport(t *testing.T) {
	root, main, wt := layout(t)
	home := testgit.TempDir(t)
	testgit.WriteFile(t, filepath.Join(root, "plain", "src", "x.js"), "x")
	outside := testgit.TempDir(t)
	testgit.WriteFile(t, filepath.Join(outside, "node_modules", "x.js"), "x")
	opts := scan.Options{Roots: []string{root}, Home: home, Policy: cleanup.DefaultPolicy(), Now: later(10)}
	svc := service(fakeProcs{})

	tests := []struct {
		name string
		kind cleanup.Kind
		path string
	}{
		{"main repo as worktree", cleanup.KindWorktree, main},
		{"plain dir as worktree", cleanup.KindWorktree, filepath.Join(root, "plain")},
		{"missing worktree", cleanup.KindWorktree, filepath.Join(root, "gone")},
		{"worktree outside roots", cleanup.KindWorktree, outside},
		{"node_modules outside roots", cleanup.KindNodeModules, filepath.Join(outside, "node_modules")},
		{"wrong basename", cleanup.KindNodeModules, filepath.Join(root, "plain", "src")},
		{"unknown cache", cleanup.KindCache, filepath.Join(home, ".npm")},
		{"missing known cache", cleanup.KindCache, filepath.Join(home, ".cache", "uv")},
		{"unknown kind", cleanup.Kind("docker"), wt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if c, err := svc.Classify(opts, tt.kind, tt.path); err == nil {
				t.Fatalf("expected error, got %+v", c)
			}
		})
	}
}

func TestPlanRecordsPhaseTimings(t *testing.T) {
	root, _, _ := layout(t)
	p := run(t, service(fakeProcs{}), later(10), root)
	var names []string
	for _, ph := range p.Timings {
		names = append(names, ph.Name)
	}
	want := "walk,lsof,git,pnpm,nvm,sizing"
	if strings.Join(names, ",") != want {
		t.Fatalf("phases = %v, want %s", names, want)
	}
}

// richLayout builds worktrees (clean, dirty, busy), node_modules in repos, worktrees and
// plain projects, caches, and hardlinks shared between keep and safe candidates.
func richLayout(t *testing.T) (root, home string, procs fakeProcs) {
	t.Helper()
	root, home = testgit.TempDir(t), testgit.TempDir(t)
	main := filepath.Join(root, "app")
	testgit.InitRepo(t, main)
	testgit.WriteFile(t, filepath.Join(main, ".gitignore"), "node_modules/\n.claude/\n")
	testgit.Run(t, main, "add", ".gitignore")
	testgit.Run(t, main, "commit", "-q", "-m", "ignore")
	var nms []string
	for i := range 6 {
		wt := filepath.Join(root, fmt.Sprintf("wt%d", i))
		testgit.AddWorktree(t, main, wt, fmt.Sprintf("b%d", i))
		nm := filepath.Join(wt, "node_modules")
		for j := range 20 {
			testgit.WriteFile(t, filepath.Join(nm, fmt.Sprintf("p%d", j%5), fmt.Sprintf("f%d.js", j)), strings.Repeat("y", 100*(j+1)))
		}
		nms = append(nms, nm)
	}
	testgit.WriteFile(t, filepath.Join(root, "wt1", "README"), "dirty\n")
	shared := filepath.Join(nms[0], "shared.bin")
	testgit.WriteFile(t, shared, strings.Repeat("s", 300_000))
	for _, nm := range nms[1:] {
		if err := os.Link(shared, filepath.Join(nm, "shared.bin")); err != nil {
			t.Fatal(err)
		}
	}
	testgit.WriteFile(t, filepath.Join(main, "web", "node_modules", "x.js"), "x")
	testgit.WriteFile(t, filepath.Join(root, "plain", "node_modules", "x.js"), "x")
	testgit.WriteFile(t, filepath.Join(home, ".npm", "_cacache", "i"), "i")
	testgit.WriteFile(t, filepath.Join(home, ".cache", "uv", "w"), "w")
	// wt5 is in use, so its node_modules (and the shared inode) must be attributed to keep.
	procs = fakeProcs{procs: []cleanup.Process{{PID: 5, Command: "vite", Cwd: filepath.Join(root, "wt5")}}}
	return root, home, procs
}

func TestParallelScanIsIdenticalToSequential(t *testing.T) {
	root, home, procs := richLayout(t)
	now := later(10)
	scanWith := func(jobs int) scan.Plan {
		p := service(procs).Run(scan.Options{Roots: []string{root}, Home: home, Policy: cleanup.DefaultPolicy(), Now: now, Jobs: jobs})
		p.Timings = nil
		return p
	}
	want := scanWith(1)
	if len(want.Candidates) < 14 {
		t.Fatalf("fixture too small:%s", describe(want))
	}
	for _, jobs := range []int{8, 32} {
		for range 3 {
			if got := scanWith(jobs); !reflect.DeepEqual(got, want) {
				t.Fatalf("jobs %d differs from jobs 1:\n got:%s\nwant:%s", jobs, describe(got), describe(want))
			}
		}
	}
}

func TestSharedInodeStaysWithKeepUnderConcurrency(t *testing.T) {
	root, home, procs := richLayout(t)
	for _, jobs := range []int{1, 8, 32} {
		p := service(procs).Run(scan.Options{Roots: []string{root}, Home: home, Policy: cleanup.DefaultPolicy(), Now: later(10), Jobs: jobs})
		busy := find(t, p, cleanup.KindNodeModules, filepath.Join(root, "wt5", "node_modules"))
		if busy.Verdict != cleanup.Keep || busy.Bytes < 300_000 {
			t.Fatalf("jobs %d: kept node_modules must own the shared inode: %s %d", jobs, busy.Verdict, busy.Bytes)
		}
		for i := range 5 {
			c := find(t, p, cleanup.KindNodeModules, filepath.Join(root, fmt.Sprintf("wt%d", i), "node_modules"))
			if c.Verdict == cleanup.Safe && c.Bytes >= 300_000 {
				t.Fatalf("jobs %d: safe %s counted the shared inode (%d bytes)", jobs, c.Path, c.Bytes)
			}
		}
	}
}

type fakePnpm struct {
	runners []cleanup.PnpmRunner
	errs    []error
}

func (f fakePnpm) Discover(string) ([]cleanup.PnpmRunner, []error) { return f.runners, f.errs }

func (f fakePnpm) StorePath(r cleanup.PnpmRunner, _ string) (string, error) {
	for _, x := range f.runners {
		if x.Exec == r.Exec && x.Version == r.Version {
			return x.StorePath, nil
		}
	}
	return "", errors.New("runner gone")
}

// ageTree sets the mtime of path and everything below it to t.
func ageTree(t *testing.T, path string, when time.Time) {
	t.Helper()
	err := filepath.WalkDir(path, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, when, when)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func pinRepo(t *testing.T, dir, packageManager string) {
	t.Helper()
	testgit.InitRepo(t, dir)
	testgit.WriteFile(t, filepath.Join(dir, "package.json"), `{"name":"x","packageManager":"`+packageManager+`"}`)
}

func TestPnpmStoresAreClassifiedWithDiscoveredRunners(t *testing.T) {
	root, home := testgit.TempDir(t), testgit.TempDir(t)
	store := filepath.Join(home, "Library", "pnpm", "store")
	for _, v := range []string{"v3", "v10", "v11"} {
		testgit.WriteFile(t, filepath.Join(store, v, "files", "00", "f"), strings.Repeat("p", 50_000))
	}
	testgit.WriteFile(t, filepath.Join(store, "tmp", "x"), "not a version")
	ageTree(t, filepath.Join(store, "v3"), time.Now().Add(-60*cleanup.Day))
	pinRepo(t, filepath.Join(root, "a"), "pnpm@9.15.0")
	pinRepo(t, filepath.Join(root, "b"), "pnpm@9.1.0+sha512.abc")
	pinRepo(t, filepath.Join(root, "c"), "pnpm@11.7.0")
	pinRepo(t, filepath.Join(root, "d"), "yarn@4.0.0")

	active := cleanup.PnpmRunner{Exec: "/n/pnpm", Version: "11.7.0", Active: true, StorePath: store + "/v11"}
	// A 9.x runner that reports v10: the mapping follows the reported path.
	nine := cleanup.PnpmRunner{Exec: "/usr/bin/corepack", Version: "9.15.0", Corepack: true, StorePath: store + "/v10"}
	svc := service(fakeProcs{})
	svc.Pnpm = fakePnpm{runners: []cleanup.PnpmRunner{active, nine}, errs: []error{errors.New("corepack pnpm@10.6.2: Network access disabled")}}
	opts := scan.Options{Roots: []string{root}, Home: home, Policy: cleanup.DefaultPolicy(), Now: time.Now()}
	p := svc.Run(opts)

	v10 := find(t, p, cleanup.KindPnpmStore, store+"/v10")
	if v10.Verdict != cleanup.Safe || v10.Runner == nil || *v10.Runner != nine || v10.Bytes != 0 {
		t.Fatalf("v10 = %+v", v10)
	}
	evidence(t, v10, "pinned by 2 checkouts")
	evidence(t, v10, "reclaim unknown (APFS clones)")
	v11 := find(t, p, cleanup.KindPnpmStore, store+"/v11")
	if v11.Verdict != cleanup.Safe || *v11.Runner != active {
		t.Fatalf("v11 = %+v", v11)
	}
	evidence(t, v11, "pinned by 1 checkouts")
	v3 := find(t, p, cleanup.KindPnpmStore, store+"/v3")
	if v3.Verdict != cleanup.NeedsReview || v3.Runner != nil {
		t.Fatalf("v3 = %+v", v3)
	}
	absent(t, p, store)
	absent(t, p, filepath.Join(store, "tmp"))
	if p.Totals.ByKind[cleanup.KindPnpmStore] != 0 {
		t.Fatalf("pnpm stores never count as reclaimable bytes: %d", p.Totals.ByKind[cleanup.KindPnpmStore])
	}
	if !hasError(p, "Network access disabled") {
		t.Fatalf("runner errors must be reported: %+v", p.Errors)
	}
	for _, c := range []cleanup.Candidate{v3, v10, v11} {
		fresh, err := svc.Classify(opts, cleanup.KindPnpmStore, c.Path)
		if err != nil || fresh.Verdict != c.Verdict || !reflect.DeepEqual(fresh.Runner, c.Runner) || !reflect.DeepEqual(fresh.Evidence, c.Evidence) {
			t.Fatalf("Classify(%s) = %+v, %v; scan said %+v", c.Path, fresh, err, c)
		}
	}
	if _, err := svc.Classify(opts, cleanup.KindPnpmStore, store); err == nil {
		t.Fatal("the store root is not a candidate")
	}
}

func hasError(p scan.Plan, substr string) bool {
	for _, e := range p.Errors {
		if strings.Contains(e.Message, substr) {
			return true
		}
	}
	return false
}

func TestPnpmStoreRootComesFromTheActiveRunner(t *testing.T) {
	home := testgit.TempDir(t)
	custom := filepath.Join(home, "custom-store")
	testgit.WriteFile(t, filepath.Join(custom, "v10", "files", "00", "f"), "f")
	testgit.WriteFile(t, filepath.Join(home, "Library", "pnpm", "store", "v3", "files", "00", "f"), "f")
	svc := service(fakeProcs{})
	svc.Pnpm = fakePnpm{runners: []cleanup.PnpmRunner{{Exec: "/n/pnpm", Version: "10.33.0", Active: true, StorePath: custom + "/v10"}}}
	p := svc.Run(scan.Options{Roots: []string{testgit.TempDir(t)}, Home: home, Policy: cleanup.DefaultPolicy(), Now: time.Now()})
	find(t, p, cleanup.KindPnpmStore, custom+"/v10")
	absent(t, p, filepath.Join(home, "Library", "pnpm", "store", "v3"))
}

func TestPnpmStoreRecencyIgnoresTheStoreRootMtime(t *testing.T) {
	home := testgit.TempDir(t)
	v3 := filepath.Join(home, "Library", "pnpm", "store", "v3")
	testgit.WriteFile(t, filepath.Join(v3, "files", "ab", "old"), "o")
	ageTree(t, filepath.Join(home, "Library"), time.Now().Add(-100*cleanup.Day))
	svc := service(fakeProcs{})
	svc.Pnpm = fakePnpm{}
	opts := scan.Options{Roots: []string{testgit.TempDir(t)}, Home: home, Policy: cleanup.DefaultPolicy(), Now: time.Now()}
	if c := find(t, svc.Run(opts), cleanup.KindPnpmStore, v3); c.Verdict != cleanup.NeedsReview {
		t.Fatalf("fully idle store = %s", c.Verdict)
	}

	// pnpm writes a new file: files/ab changes, while the store root and v3 stay old.
	testgit.WriteFile(t, filepath.Join(v3, "files", "ab", "new"), "n")
	old := time.Now().Add(-100 * cleanup.Day)
	for _, d := range []string{filepath.Dir(v3), v3, filepath.Join(v3, "files")} {
		if err := os.Chtimes(d, old, old); err != nil {
			t.Fatal(err)
		}
	}
	c := find(t, svc.Run(opts), cleanup.KindPnpmStore, v3)
	if c.Verdict != cleanup.Keep {
		t.Fatalf("recently written store = %s %v", c.Verdict, c.Evidence)
	}
	if !strings.Contains(c.Reason, "written 0 days ago") {
		t.Fatalf("reason = %q", c.Reason)
	}
	evidence(t, c, "last write "+time.Now().Format("2006-01-02"))
}

type fakeNode struct{ path string }

func (f fakeNode) ActiveNode() (string, error) { return f.path, nil }

// nvmWorld is an nvm install tree where each version is kept for one reason, plus one
// unused version.
type nvmWorld struct {
	root, home, nvm string
	opts            scan.Options
	svc             scan.Service
}

func (w nvmWorld) ver(v string) string { return filepath.Join(w.nvm, "versions", "node", v) }

func newNvmWorld(t *testing.T) nvmWorld {
	t.Helper()
	w := nvmWorld{root: testgit.TempDir(t), home: testgit.TempDir(t)}
	w.nvm = filepath.Join(w.home, ".nvm")
	for _, v := range []string{"v18.20.8", "v20.19.4", "v21.7.3", "v22.13.1", "v23.0.0", "v24.14.1", "v24.22.1", "v25.8.0"} {
		testgit.WriteFile(t, filepath.Join(w.ver(v), "bin", "node"), strings.Repeat("n", 40_000))
		testgit.WriteFile(t, filepath.Join(w.ver(v), "lib", "node_modules", "npm", "package.json"), "{}")
		testgit.WriteFile(t, filepath.Join(w.ver(v), "lib", "node_modules", "corepack", "package.json"), "{}")
	}
	testgit.WriteFile(t, filepath.Join(w.ver("v18.20.8"), "lib", "node_modules", "eas-cli", "package.json"), "{}")
	testgit.WriteFile(t, filepath.Join(w.ver("v18.20.8"), "lib", "node_modules", "@scope", "tool", "package.json"), "{}")
	testgit.WriteFile(t, filepath.Join(w.ver("v18.20.8"), "lib", "node_modules", ".package-lock.json"), "{}")
	testgit.WriteFile(t, filepath.Join(w.nvm, "versions", "node", "README"), "not a version")
	testgit.WriteFile(t, filepath.Join(w.nvm, "nvm.sh"), "# nvm")
	testgit.WriteFile(t, filepath.Join(w.nvm, "alias", "default"), "24\n")
	testgit.WriteFile(t, filepath.Join(w.nvm, "alias", "lts", "*"), "lts/jod")
	testgit.WriteFile(t, filepath.Join(w.nvm, "alias", "lts", "jod"), "v22.99.0")

	pinRepo(t, filepath.Join(w.root, "a"), "pnpm@10.0.0")
	testgit.WriteFile(t, filepath.Join(w.root, "a", ".nvmrc"), "24.14\n")
	testgit.WriteFile(t, filepath.Join(w.root, "a", "package.json"), `{"engines":{"node":">=18 <21"}}`)
	testgit.WriteFile(t, filepath.Join(w.root, "plain", "sub", ".node-version"), "v22\n")
	testgit.WriteFile(t, filepath.Join(w.root, "missing", ".nvmrc"), "24.22.2")
	testgit.WriteFile(t, filepath.Join(w.root, "empty", ".nvmrc"), "\n")
	testgit.WriteFile(t, filepath.Join(w.home, "Library", "LaunchAgents", "watchman.plist"),
		"<string>"+w.ver("v20.19.4")+"/bin/node</string>")
	testgit.WriteFile(t, filepath.Join(w.home, ".zshrc"), "# "+w.ver("v18.20.80")+"/bin\n")
	store := filepath.Join(w.home, "Library", "pnpm", "store", "v10")
	testgit.WriteFile(t, filepath.Join(store, "files", "00", "f"), "f")

	w.svc = service(fakeProcs{procs: []cleanup.Process{{PID: 9, Command: "node", Cwd: "/", Exe: filepath.Join(w.ver("v23.0.0"), "bin", "node")}}})
	w.svc.Pnpm = fakePnpm{runners: []cleanup.PnpmRunner{{Exec: filepath.Join(w.ver("v21.7.3"), "bin", "pnpm"), Version: "10.0.0", Active: true, StorePath: store}}}
	w.svc.Node = fakeNode{path: filepath.Join(w.ver("v25.8.0"), "bin", "node")}
	w.opts = scan.Options{
		Roots: []string{w.root}, Home: w.home, NvmDir: w.nvm, Policy: cleanup.DefaultPolicy(), Now: time.Now(),
		NodeRefFiles: []string{filepath.Join(w.home, ".zshrc"), filepath.Join(w.home, ".bashrc")},
		NodeRefDirs:  []string{filepath.Join(w.home, "Library", "LaunchAgents")},
	}
	return w
}

func TestNvmNodeVersionsAreKeptForEachReason(t *testing.T) {
	w := newNvmWorld(t)
	p := w.svc.Run(w.opts)
	keeps := map[string]string{
		"v20.19.4": "referenced by " + filepath.Join(w.home, "Library", "LaunchAgents", "watchman.plist"),
		"v21.7.3":  "hosts the pnpm runner devsweep uses for " + filepath.Join(w.home, "Library", "pnpm", "store", "v10"),
		"v22.13.1": "pinned by 1 files: " + filepath.Join(w.root, "plain", "sub", ".node-version"),
		"v23.0.0":  "running: pid 9 (node)",
		"v24.14.1": "pinned by 1 files: " + filepath.Join(w.root, "a", ".nvmrc"),
		"v24.22.1": "target of the nvm default alias (24)",
		"v25.8.0":  "active: the node on PATH",
	}
	for v, ev := range keeps {
		c := find(t, p, cleanup.KindNvmNode, w.ver(v))
		if c.Verdict != cleanup.Keep {
			t.Errorf("%s = %s (%s)", v, c.Verdict, c.Reason)
		}
		evidence(t, c, ev)
	}
	safe := find(t, p, cleanup.KindNvmNode, w.ver("v18.20.8"))
	if safe.Verdict != cleanup.Safe || safe.Bytes < 40_000 {
		t.Fatalf("v18.20.8 = %s %d bytes: %v", safe.Verdict, safe.Bytes, safe.Evidence)
	}
	evidence(t, safe, "global packages that disappear with it: @scope/tool, eas-cli")
	evidence(t, safe, "satisfies engines.node of 1 of 1 checkouts")
	evidence(t, safe, "weak signal")
	evidence(t, safe, "resolve to no installed version: "+filepath.Join(w.root, "missing", ".nvmrc")+" (24.22.2)")
	evidence(t, safe, "empty pin file: "+filepath.Join(w.root, "empty", ".nvmrc"))
	absent(t, p, filepath.Join(w.nvm, "versions", "node", "README"))
	if p.Totals.ByKind[cleanup.KindNvmNode] != safe.Bytes {
		t.Fatalf("nvm total %d, want only the safe version's %d", p.Totals.ByKind[cleanup.KindNvmNode], safe.Bytes)
	}

	for _, c := range p.Candidates {
		if c.Kind != cleanup.KindNvmNode {
			continue
		}
		fresh, err := w.svc.Classify(w.opts, cleanup.KindNvmNode, c.Path)
		// Classify never measures, so size evidence is absent; everything else must agree.
		if err != nil || fresh.Verdict != c.Verdict || fresh.Reason != c.Reason || !reflect.DeepEqual(fresh.Evidence, c.Evidence[:len(fresh.Evidence)]) {
			t.Fatalf("Classify(%s) = %+v, %v; scan said %+v", c.Path, fresh, err, c)
		}
	}
	if _, err := w.svc.Classify(w.opts, cleanup.KindNvmNode, filepath.Join(w.nvm, "versions", "node", "README")); err == nil {
		t.Fatal("README is not a version")
	}
}

func TestNvmDefaultAliasUnresolvableIsNoted(t *testing.T) {
	w := newNvmWorld(t)
	testgit.WriteFile(t, filepath.Join(w.nvm, "alias", "default"), ".")
	c := find(t, w.svc.Run(w.opts), cleanup.KindNvmNode, w.ver("v24.22.1"))
	if c.Verdict != cleanup.Safe {
		t.Fatalf("without a resolvable default, v24.22.1 is unused: %s %v", c.Verdict, c.Evidence)
	}
	evidence(t, c, `default alias "." does not resolve to an installed version`)
}

func TestNvmDefaultAliasFollowsLtsAliases(t *testing.T) {
	w := newNvmWorld(t)
	testgit.WriteFile(t, filepath.Join(w.nvm, "alias", "lts", "jod"), "v22.13.1")
	testgit.WriteFile(t, filepath.Join(w.nvm, "alias", "default"), "lts/*")
	evidence(t, find(t, w.svc.Run(w.opts), cleanup.KindNvmNode, w.ver("v22.13.1")), "target of the nvm default alias (lts/*)")
}

func TestNvmUnknownProcessesNeedReview(t *testing.T) {
	w := newNvmWorld(t)
	w.svc.Procs = fakeProcs{err: errors.New("lsof missing")}
	if c := find(t, w.svc.Run(w.opts), cleanup.KindNvmNode, w.ver("v18.20.8")); c.Verdict != cleanup.NeedsReview {
		t.Fatalf("v18.20.8 = %s", c.Verdict)
	}
}

func TestNvmUnreadableReferenceFileIsAnError(t *testing.T) {
	w := newNvmWorld(t)
	locked := filepath.Join(w.home, ".bashrc")
	testgit.WriteFile(t, locked, w.ver("v18.20.8"))
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o644) })
	p := w.svc.Run(w.opts)
	if !p.HasPermissionErrors() {
		t.Fatalf("unreadable reference file must be reported: %+v", p.Errors)
	}
}

func TestNoNvmDirMeansNoNvmCandidates(t *testing.T) {
	w := newNvmWorld(t)
	w.opts.NvmDir = filepath.Join(w.home, "nope")
	for _, c := range w.svc.Run(w.opts).Candidates {
		if c.Kind == cleanup.KindNvmNode {
			t.Fatalf("unexpected %+v", c)
		}
	}
}
