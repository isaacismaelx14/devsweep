package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/apply"
	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
)

type fakeApplier struct {
	got      *apply.Request
	outcomes []apply.Outcome
	summary  apply.Summary
}

func (f *fakeApplier) Run(req apply.Request, rep apply.Reporter) apply.Summary {
	f.got = &req
	rep.Start(len(f.outcomes))
	for _, o := range f.outcomes {
		rep.Candidate(o)
	}
	rep.Done(f.summary)
	return f.summary
}

func writePlan(t *testing.T, plan scan.Plan) string {
	t.Helper()
	var buf bytes.Buffer
	if err := writeJSON(&buf, plan); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runApplyCLI(t *testing.T, a *fakeApplier, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(append([]string{"apply"}, args...), Env{
		Home: "/home/u", Cwd: "/work", NvmDir: "/home/u/.nvm", Now: func() time.Time { return fixedNow },
		Scanner: &fakeScanner{}, Applier: a, Stdout: &out, Stderr: &errOut,
	})
	return code, out.String(), errOut.String()
}

func TestApplyUsageErrors(t *testing.T) {
	plan := writePlan(t, samplePlan())
	bad := filepath.Join(t.TempDir(), "v2.json")
	_ = os.WriteFile(bad, []byte(`{"schema_version":2,"candidates":[]}`), 0o600)
	garbage := filepath.Join(t.TempDir(), "garbage.json")
	_ = os.WriteFile(garbage, []byte(`not json`), 0o600)

	tests := []struct {
		name string
		args []string
		msg  string
	}{
		{"missing plan", []string{"aaaa"}, "--plan"},
		{"no ids", []string{"--plan", plan}, "IDs or --all-safe"},
		{"ids and all-safe", []string{"--plan", plan, "--all-safe", "aaaa"}, "not both"},
		{"unknown flag", []string{"--plan", plan, "--force", "aaaa"}, "force"},
		{"unreadable plan", []string{"--plan", "/nonexistent/plan.json", "aaaa"}, "plan"},
		{"invalid json", []string{"--plan", garbage, "aaaa"}, "plan"},
		{"wrong schema", []string{"--plan", bad, "aaaa"}, "schema_version 2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &fakeApplier{}
			code, _, stderr := runApplyCLI(t, a, tt.args...)
			if code != ExitUsage || !strings.Contains(stderr, tt.msg) {
				t.Fatalf("exit %d stderr %q, want usage error mentioning %q", code, stderr, tt.msg)
			}
			if a.got != nil {
				t.Fatal("applier must not run")
			}
		})
	}
}

func TestApplyParsesPlanAndFlags(t *testing.T) {
	src := samplePlan()
	src.Policy.MinIdle = 7 * cleanup.Day
	plan := writePlan(t, src)
	a := &fakeApplier{}
	if code, _, stderr := runApplyCLI(t, a, "aaaa", "--plan", plan, "--yes", "bbbb", "aaaa"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	r := a.got
	if !r.Execute || r.AllSafe || strings.Join(r.IDs, ",") != "aaaa,bbbb,aaaa" || r.Home != "/home/u" || !r.Now().Equal(fixedNow) {
		t.Fatalf("request = %+v", r)
	}
	p := r.Plan
	if p.SchemaVersion != 1 || strings.Join(p.Roots, ",") != "/home/u/Development" ||
		p.Policy != (cleanup.Policy{MinIdle: 7 * cleanup.Day, RepoMinIdle: 14 * cleanup.Day}) {
		t.Fatalf("plan header = %+v", p)
	}
	if len(p.Candidates) != 2 {
		t.Fatalf("candidates = %+v", p.Candidates)
	}
	got, want := p.Candidates[0], src.Candidates[0]
	if got.ID != want.ID || got.Kind != want.Kind || got.Path != want.Path || got.Bytes != want.Bytes || got.Verdict != want.Verdict {
		t.Fatalf("candidate = %+v, want %+v", got, want)
	}
}

func TestApplyDefaultsToDryRunAndAllSafe(t *testing.T) {
	a := &fakeApplier{}
	runApplyCLI(t, a, "--plan", writePlan(t, samplePlan()), "--all-safe")
	if a.got.Execute || !a.got.AllSafe || len(a.got.IDs) != 0 {
		t.Fatalf("request = %+v", a.got)
	}
}

func TestApplyNDJSON(t *testing.T) {
	a := &fakeApplier{
		outcomes: []apply.Outcome{
			{ID: "aaaa", Path: "/home/u/Development/app-wt", Kind: cleanup.KindWorktree, Status: apply.Removed, Reason: "clean", FreedBytes: 2500},
			{ID: "zzzz", Status: apply.Skipped, Reason: "id not in plan"},
		},
		summary: apply.Summary{Removed: 1, Skipped: 1, FreedBytes: 2500},
	}
	code, stdout, _ := runApplyCLI(t, a, "--plan", writePlan(t, samplePlan()), "--json", "--yes", "aaaa", "zzzz")
	if code != ExitSkipped {
		t.Fatalf("exit = %d", code)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 4 {
		t.Fatalf("want 4 NDJSON lines, got %d:\n%s", len(lines), stdout)
	}
	var events []map[string]any
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("line %q: %v", l, err)
		}
		events = append(events, m)
	}
	if events[0]["event"] != "start" || events[0]["total"] != float64(2) || events[0]["dry_run"] != false {
		t.Errorf("start = %v", events[0])
	}
	c := events[1]
	if c["event"] != "candidate" || c["id"] != "aaaa" || c["kind"] != "worktree" || c["status"] != "removed" ||
		c["path"] != "/home/u/Development/app-wt" || c["reason"] != "clean" || c["freed_bytes"] != float64(2500) {
		t.Errorf("candidate = %v", c)
	}
	d := events[3]
	if d["event"] != "done" || d["removed"] != float64(1) || d["skipped"] != float64(1) || d["failed"] != float64(0) ||
		d["would_remove"] != float64(0) || d["freed_bytes"] != float64(2500) {
		t.Errorf("done = %v", d)
	}
}

func TestApplyHumanLog(t *testing.T) {
	a := &fakeApplier{
		outcomes: []apply.Outcome{{ID: "aaaa", Path: "/home/u/Development/app-wt", Kind: cleanup.KindWorktree, Status: apply.WouldRemove, Reason: "clean", FreedBytes: 2_500_000_000}},
		summary:  apply.Summary{DryRun: true, WouldRemove: 1, FreedBytes: 2_500_000_000},
	}
	_, stdout, _ := runApplyCLI(t, a, "--plan", writePlan(t, samplePlan()), "aaaa")
	for _, want := range []string{"Dry run", "--yes", "would_remove", "2.5 GB", "~/Development/app-wt", "clean", "would remove 1"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("log lacks %q:\n%s", want, stdout)
		}
	}
}

func TestApplyExitCodes(t *testing.T) {
	tests := []struct {
		name string
		s    apply.Summary
		want int
	}{
		{"all removed", apply.Summary{Removed: 3}, ExitOK},
		{"dry run", apply.Summary{DryRun: true, WouldRemove: 2}, ExitOK},
		{"nothing selected", apply.Summary{}, ExitOK},
		{"skipped", apply.Summary{Removed: 1, Skipped: 1}, ExitSkipped},
		{"permission", apply.Summary{Skipped: 1, PermissionDenied: 1}, ExitPermission},
		{"failed", apply.Summary{Failed: 1}, ExitFailed},
		{"failed wins over permission and skipped", apply.Summary{Failed: 1, Skipped: 2, PermissionDenied: 1}, ExitFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := applyExitCode(tt.s); got != tt.want {
				t.Fatalf("exit = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestApplyPassesNvmDir(t *testing.T) {
	a := &fakeApplier{}
	runApplyCLI(t, a, "--plan", writePlan(t, samplePlan()), "aaaa")
	if a.got == nil || a.got.NvmDir != "/home/u/.nvm" {
		t.Fatalf("request = %+v", a.got)
	}
}
