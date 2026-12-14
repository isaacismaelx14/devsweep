package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/adapters/cli"
	"github.com/isaacismaelx14/devsweep/internal/adapters/fsys"
	"github.com/isaacismaelx14/devsweep/internal/adapters/gitrepo"
	"github.com/isaacismaelx14/devsweep/internal/adapters/reclaim"
	"github.com/isaacismaelx14/devsweep/internal/apply"
	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
	"github.com/isaacismaelx14/devsweep/internal/testgit"
)

type procList []cleanup.Process

func (p procList) List() ([]cleanup.Process, error) { return p, nil }

// world is a real repo layout in temp dirs, driven through the real CLI wiring.
type world struct {
	t                 *testing.T
	root, home        string
	main, wt, wtNM    string
	plainNM, planPath string
	procs             procList
	pnpm              scan.PnpmRunners
	now               time.Time
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, root: testgit.TempDir(t), home: testgit.TempDir(t), now: time.Now().Add(20 * cleanup.Day)}
	w.main = filepath.Join(w.root, "app")
	w.wt = filepath.Join(w.root, "app-feature")
	testgit.InitRepo(t, w.main)
	testgit.WriteFile(t, filepath.Join(w.main, ".gitignore"), "node_modules/\n")
	testgit.Run(t, w.main, "add", ".gitignore")
	testgit.Run(t, w.main, "commit", "-q", "-m", "ignore")
	testgit.AddWorktree(t, w.main, w.wt, "feature/x")
	w.wtNM = filepath.Join(w.wt, "node_modules")
	testgit.WriteFile(t, filepath.Join(w.wtNM, "pkg", "index.js"), strings.Repeat("x", 50_000))
	w.plainNM = filepath.Join(w.root, "scratch", "node_modules")
	testgit.WriteFile(t, filepath.Join(w.plainNM, "a.js"), "a")
	w.planPath = filepath.Join(testgit.TempDir(t), "plan.json")
	return w
}

func (w *world) env(stdout *bytes.Buffer) cli.Env {
	git := gitrepo.Repo{BaseEnv: testgit.Env()}
	scanner := scan.Service{FS: fsys.OS{}, Git: git, Procs: w.procs, NewSizer: func() scan.Sizer { return fsys.NewSizer() }, Pnpm: w.pnpm}
	return cli.Env{
		Home: w.home, Cwd: w.root, Now: func() time.Time { return w.now },
		Scanner: scanner,
		Applier: apply.Service{
			Classifier: scanner, FS: fsys.OS{}, Git: git,
			Executor: reclaim.Executor{Runner: reclaim.ExecRunner{}, BaseEnv: testgit.Env()},
			Pnpm:     w.pnpm,
		},
		Stdout: stdout, Stderr: &bytes.Buffer{},
	}
}

// scan writes the plan file and returns candidate IDs keyed by path.
func (w *world) scan() map[string]string {
	w.t.Helper()
	var out bytes.Buffer
	if code := cli.Run([]string{"scan", "--root", w.root, "--json"}, w.env(&out)); code != cli.ExitOK {
		w.t.Fatalf("scan exit %d", code)
	}
	if err := os.WriteFile(w.planPath, out.Bytes(), 0o600); err != nil {
		w.t.Fatal(err)
	}
	var doc struct {
		Candidates []struct{ ID, Path, Verdict string }
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		w.t.Fatal(err)
	}
	ids := map[string]string{}
	for _, c := range doc.Candidates {
		ids[c.Path] = c.ID
		ids[c.Path+"#verdict"] = c.Verdict
	}
	return ids
}

func (w *world) apply(args ...string) (int, []map[string]any) {
	w.t.Helper()
	var out bytes.Buffer
	code := cli.Run(append([]string{"apply", "--plan", w.planPath, "--json"}, args...), w.env(&out))
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			w.t.Fatalf("bad NDJSON line %q: %v", line, err)
		}
		events = append(events, m)
	}
	return code, events
}

func candidateEvents(events []map[string]any) []map[string]any {
	var out []map[string]any
	for _, e := range events {
		if e["event"] == "candidate" {
			out = append(out, e)
		}
	}
	return out
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	return err == nil
}

func requireSafe(t *testing.T, ids map[string]string, path string) string {
	t.Helper()
	if ids[path+"#verdict"] != "safe" {
		t.Fatalf("%s should be safe in the plan, got %q", path, ids[path+"#verdict"])
	}
	return ids[path]
}

func TestE2ECleanWorktreeIsRemovedAndBranchKept(t *testing.T) {
	w := newWorld(t)
	id := requireSafe(t, w.scan(), w.wt)
	code, events := w.apply("--yes", id)
	if code != cli.ExitOK {
		t.Fatalf("exit %d: %v", code, events)
	}
	if c := candidateEvents(events); len(c) != 1 || c[0]["status"] != "removed" {
		t.Fatalf("events = %v", events)
	}
	if exists(t, w.wt) {
		t.Fatal("worktree still exists")
	}
	if out := testgit.Run(t, w.main, "branch", "--list", "feature/x"); !strings.Contains(out, "feature/x") {
		t.Fatalf("branch deleted: %q", out)
	}
}

func TestE2EAllSafeRemovesNestedNodeModulesBeforeItsWorktree(t *testing.T) {
	w := newWorld(t)
	ids := w.scan()
	requireSafe(t, ids, w.wtNM)
	requireSafe(t, ids, w.wt)
	code, events := w.apply("--yes", "--all-safe")
	if code != cli.ExitOK {
		t.Fatalf("exit %d: %v", code, events)
	}
	c := candidateEvents(events)
	if len(c) != 3 || c[0]["path"] != w.wtNM || c[1]["path"] != w.plainNM || c[2]["path"] != w.wt {
		t.Fatalf("order/events = %v", c)
	}
	for _, e := range c {
		if e["status"] != "removed" {
			t.Errorf("event = %v", e)
		}
	}
	if exists(t, w.wt) || exists(t, w.plainNM) || !exists(t, w.main) {
		t.Fatal("wrong things removed")
	}
}

func TestE2EWorktreeDirtiedAfterScanIsSkipped(t *testing.T) {
	w := newWorld(t)
	id := requireSafe(t, w.scan(), w.wt)
	testgit.WriteFile(t, filepath.Join(w.wt, "README"), "new work\n")

	code, events := w.apply("--yes", id)
	if code != cli.ExitSkipped {
		t.Fatalf("exit %d, want %d: %v", code, cli.ExitSkipped, events)
	}
	c := candidateEvents(events)[0]
	if c["status"] != "skipped" || !strings.Contains(c["reason"].(string), "no longer safe") {
		t.Fatalf("event = %v", c)
	}
	if b, _ := os.ReadFile(filepath.Join(w.wt, "README")); string(b) != "new work\n" {
		t.Fatal("dirty worktree was touched")
	}
}

func TestE2EWorktreeInUseIsSkipped(t *testing.T) {
	w := newWorld(t)
	id := requireSafe(t, w.scan(), w.wt)
	w.procs = procList{{PID: 4242, Command: "node", Cwd: filepath.Join(w.wt, "src")}}

	code, events := w.apply("--yes", id)
	c := candidateEvents(events)[0]
	if code != cli.ExitSkipped || c["status"] != "skipped" || !strings.Contains(c["reason"].(string), "in use") {
		t.Fatalf("exit %d event %v", code, c)
	}
	if !exists(t, w.wt) {
		t.Fatal("worktree in use was removed")
	}
}

func TestE2ETamperedPlanIDIsRefused(t *testing.T) {
	w := newWorld(t)
	id := requireSafe(t, w.scan(), w.plainNM)
	raw, err := os.ReadFile(w.planPath)
	if err != nil {
		t.Fatal(err)
	}
	// Point the safe entry at the main repo's .git while keeping its id.
	tampered := strings.Replace(string(raw), fmt.Sprintf("%q", w.plainNM), fmt.Sprintf("%q", filepath.Join(w.main, ".git")), 1)
	if tampered == string(raw) {
		t.Fatal("tampering did not change the plan")
	}
	if err := os.WriteFile(w.planPath, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}

	code, events := w.apply("--yes", id)
	c := candidateEvents(events)[0]
	if code != cli.ExitSkipped || !strings.Contains(c["reason"].(string), "tampered") {
		t.Fatalf("exit %d event %v", code, c)
	}
	if !exists(t, filepath.Join(w.main, ".git", "HEAD")) || !exists(t, w.plainNM) {
		t.Fatal("something was removed")
	}
}

func TestE2ESymlinkInPlaceOfNodeModulesIsRefused(t *testing.T) {
	w := newWorld(t)
	id := requireSafe(t, w.scan(), w.plainNM)
	precious := testgit.TempDir(t)
	testgit.WriteFile(t, filepath.Join(precious, "data.txt"), "do not delete")
	if err := os.RemoveAll(w.plainNM); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(precious, w.plainNM); err != nil {
		t.Fatal(err)
	}

	code, events := w.apply("--yes", id)
	c := candidateEvents(events)[0]
	if code != cli.ExitSkipped || !strings.Contains(c["reason"].(string), "symlink") {
		t.Fatalf("exit %d event %v", code, c)
	}
	if !exists(t, w.plainNM) || !exists(t, filepath.Join(precious, "data.txt")) {
		t.Fatal("symlink or its target was removed")
	}
}

func TestE2EDryRunChangesNothing(t *testing.T) {
	w := newWorld(t)
	ids := w.scan()
	before := snapshot(t, w.root)
	worktreesBefore := testgit.Run(t, w.main, "worktree", "list", "--porcelain")

	code, events := w.apply("--all-safe")
	if code != cli.ExitOK {
		t.Fatalf("exit %d: %v", code, events)
	}
	c := candidateEvents(events)
	if len(c) < 3 {
		t.Fatalf("expected at least 3 safe candidates, got %v (plan %v)", c, ids)
	}
	for _, e := range c {
		if e["status"] != "would_remove" {
			t.Errorf("event = %v", e)
		}
	}
	if after := snapshot(t, w.root); after != before {
		t.Fatalf("dry run changed the filesystem:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if after := testgit.Run(t, w.main, "worktree", "list", "--porcelain"); after != worktreesBefore {
		t.Fatalf("worktree list changed:\n%s\n%s", worktreesBefore, after)
	}
}

// snapshot records path, mode, size and mtime of every entry, including .git internals.
func snapshot(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s %v %d %d\n", path, fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// movingStore is a pnpm whose reported store path can change between scan and apply.
type movingStore struct{ runner cleanup.PnpmRunner }

func (m *movingStore) Discover(string) ([]cleanup.PnpmRunner, []error) {
	return []cleanup.PnpmRunner{m.runner}, nil
}

func (m *movingStore) StorePath(cleanup.PnpmRunner, string) (string, error) {
	return m.runner.StorePath, nil
}

func TestE2EPnpmStoreDryRunAndStorePathMismatch(t *testing.T) {
	w := newWorld(t)
	store := filepath.Join(w.home, "Library", "pnpm", "store", "v10")
	testgit.WriteFile(t, filepath.Join(store, "files", "00", "x"), "x")
	pnpm := &movingStore{runner: cleanup.PnpmRunner{Exec: "/nonexistent/pnpm", Version: "10.33.0", Active: true, StorePath: store}}
	w.pnpm = pnpm
	ids := w.scan()
	id := requireSafe(t, ids, store)

	code, events := w.apply(id)
	ev := candidateEvents(events)
	if code != cli.ExitOK || len(ev) != 1 || ev[0]["status"] != "would_remove" || !strings.Contains(ev[0]["reason"].(string), "would run /nonexistent/pnpm store prune") {
		t.Fatalf("dry run exit %d events %v", code, ev)
	}

	pnpm.runner.StorePath = filepath.Join(filepath.Dir(store), "v11")
	code, events = w.apply("--yes", id)
	ev = candidateEvents(events)
	if code != cli.ExitSkipped || len(ev) != 1 || ev[0]["status"] != "skipped" {
		t.Fatalf("mismatch exit %d events %v", code, ev)
	}
	if !exists(t, filepath.Join(store, "files", "00", "x")) {
		t.Fatal("store must be untouched")
	}
}
