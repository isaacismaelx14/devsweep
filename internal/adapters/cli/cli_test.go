package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
)

type fakeScanner struct {
	got  scan.Options
	plan scan.Plan
}

func (f *fakeScanner) Run(o scan.Options) scan.Plan {
	f.got = o
	return f.plan
}

var fixedNow = time.Date(2026, 12, 12, 10, 30, 0, 0, time.UTC)

func samplePlan() scan.Plan {
	cands := []cleanup.Candidate{
		{ID: "aaaa", Kind: cleanup.KindWorktree, Path: "/home/u/Development/app-wt", Bytes: 2_500_000_000,
			Reason: "clean, unlocked, unused, idle 9 days", Verdict: cleanup.Safe, Evidence: []string{"working tree clean"}},
		{ID: "bbbb", Kind: cleanup.KindNodeModules, Path: "/home/u/Development/app/node_modules", Bytes: 300_000_000,
			Reason: "used within the last 14 days", Verdict: cleanup.Keep},
	}
	return scan.Plan{
		SchemaVersion: 1,
		GeneratedAt:   fixedNow,
		Roots:         []string{"/home/u/Development"},
		Policy:        cleanup.DefaultPolicy(),
		Candidates:    cands,
		Totals:        cleanup.Summarize(cands),
		Errors:        []scan.ScanError{},
	}
}

func runCLI(t *testing.T, s *fakeScanner, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Run(args, Env{
		Home:    "/home/u",
		Cwd:     "/work",
		NvmDir:  "/home/u/.nvm",
		Now:     func() time.Time { return fixedNow },
		Scanner: s,
		Stdout:  &out,
		Stderr:  &errOut,
	})
	return code, out.String(), errOut.String()
}

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"no subcommand", nil},
		{"unknown subcommand", []string{"clean"}},
		{"unknown flag", []string{"scan", "--force"}},
		{"negative idle days", []string{"scan", "--min-idle-days", "-1"}},
		{"non numeric idle days", []string{"scan", "--min-idle-days", "soon"}},
		{"positional argument", []string{"scan", "/tmp"}},
		{"empty root", []string{"scan", "--root", ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &fakeScanner{plan: samplePlan()}
			code, stdout, stderr := runCLI(t, s, tt.args...)
			if code != ExitUsage {
				t.Fatalf("exit = %d, want %d", code, ExitUsage)
			}
			if stdout != "" || !strings.Contains(stderr, "devsweep scan") {
				t.Errorf("stdout = %q, stderr = %q; usage belongs on stderr", stdout, stderr)
			}
			if s.got.Now != (time.Time{}) {
				t.Error("scanner must not run on usage errors")
			}
		})
	}
}

func TestHelpGoesToStdout(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		code, stdout, _ := runCLI(t, &fakeScanner{}, arg)
		if code != ExitOK || !strings.Contains(stdout, "--min-idle-days") {
			t.Errorf("%s: exit %d, stdout %q", arg, code, stdout)
		}
	}
}

func TestScanDefaults(t *testing.T) {
	s := &fakeScanner{plan: samplePlan()}
	if code, _, _ := runCLI(t, s, "scan"); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	want := scan.Options{
		Roots:  []string{"/home/u/Development"},
		Home:   "/home/u",
		Policy: cleanup.Policy{MinIdle: 3 * cleanup.Day, RepoMinIdle: 14 * cleanup.Day},
		Now:    fixedNow,
	}
	if s.got.Home != want.Home || s.got.Policy != want.Policy || !s.got.Now.Equal(want.Now) ||
		len(s.got.Roots) != 1 || s.got.Roots[0] != want.Roots[0] {
		t.Fatalf("options = %+v, want %+v", s.got, want)
	}
}

func TestScanFlags(t *testing.T) {
	s := &fakeScanner{plan: samplePlan()}
	code, _, _ := runCLI(t, s, "scan", "--root", "~/code", "--root=rel/dir", "-root", "/abs", "--min-idle-days", "7", "--json")
	if code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	want := []string{"/home/u/code", filepath.Join("/work", "rel/dir"), "/abs"}
	if strings.Join(s.got.Roots, ",") != strings.Join(want, ",") {
		t.Errorf("roots = %v, want %v", s.got.Roots, want)
	}
	if s.got.Policy.MinIdle != 7*cleanup.Day || s.got.Policy.RepoMinIdle != 14*cleanup.Day {
		t.Errorf("policy = %+v", s.got.Policy)
	}
}

func TestJSONContract(t *testing.T) {
	code, stdout, _ := runCLI(t, &fakeScanner{plan: samplePlan()}, "scan", "--json")
	if code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	if doc["schema_version"] != float64(1) || doc["generated_at"] != "2026-12-12T10:30:00Z" || doc["min_idle_days"] != float64(3) {
		t.Errorf("header = %v %v %v", doc["schema_version"], doc["generated_at"], doc["min_idle_days"])
	}
	cands := doc["candidates"].([]any)
	first := cands[0].(map[string]any)
	for _, key := range []string{"id", "kind", "path", "bytes", "reason", "verdict", "evidence"} {
		if _, ok := first[key]; !ok {
			t.Errorf("candidate lacks %q: %v", key, first)
		}
	}
	if ev, ok := cands[1].(map[string]any)["evidence"].([]any); !ok || len(ev) != 0 {
		t.Errorf("missing evidence must encode as [], got %v", cands[1].(map[string]any)["evidence"])
	}
	totals := doc["totals"].(map[string]any)
	if totals["reclaimable_bytes"] != float64(2_500_000_000) {
		t.Errorf("totals = %v", totals)
	}
	byKind := totals["by_kind"].(map[string]any)
	if byKind["worktree"] != float64(2_500_000_000) || byKind["node_modules"] != float64(0) || byKind["cache"] != float64(0) {
		t.Errorf("by_kind = %v", byKind)
	}
	if errs, ok := doc["errors"].([]any); !ok || len(errs) != 0 {
		t.Errorf("errors must be [] when empty, got %v", doc["errors"])
	}
	if _, ok := first["runner"]; ok {
		t.Errorf("runner is omitted when absent: %v", first)
	}
}

func TestJSONPnpmStoreRunnerRoundTrips(t *testing.T) {
	r := &cleanup.PnpmRunner{Exec: "/usr/local/bin/corepack", Version: "9.15.0", Corepack: true, StorePath: "/home/u/Library/pnpm/store/v3"}
	plan := samplePlan()
	plan.Candidates = append(plan.Candidates, cleanup.Candidate{
		ID: cleanup.NewID(cleanup.KindPnpmStore, r.StorePath), Kind: cleanup.KindPnpmStore, Path: r.StorePath,
		Verdict: cleanup.Safe, Reason: "prunable with pnpm 9.15.0", Evidence: []string{}, Runner: r,
	})
	plan.Totals = cleanup.Summarize(plan.Candidates)
	_, stdout, _ := runCLI(t, &fakeScanner{plan: plan}, "scan", "--json")
	want := `"runner": {
        "exec": "/usr/local/bin/corepack",
        "version": "9.15.0",
        "corepack": true,
        "active": false,
        "store_path": "/home/u/Library/pnpm/store/v3"
      }`
	if !strings.Contains(stdout, want) || !strings.Contains(stdout, `"pnpm_store": 0`) {
		t.Fatalf("runner JSON missing:\n%s", stdout)
	}
	path := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(path, []byte(stdout), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readPlan(path)
	if err != nil {
		t.Fatal(err)
	}
	if c := got.Candidates[len(got.Candidates)-1]; c.Runner == nil || *c.Runner != *r {
		t.Fatalf("runner did not round-trip: %+v", c.Runner)
	}
}

func TestEmptyPlanEncodesEmptyArrays(t *testing.T) {
	_, stdout, _ := runCLI(t, &fakeScanner{plan: scan.Plan{SchemaVersion: 1, Totals: cleanup.Summarize(nil)}}, "scan", "--json")
	if !strings.Contains(stdout, `"candidates": []`) || !strings.Contains(stdout, `"errors": []`) || !strings.Contains(stdout, `"roots": []`) {
		t.Fatalf("empty arrays must not be null:\n%s", stdout)
	}
}

func TestPermissionErrorsExitThreeWithPartialResults(t *testing.T) {
	plan := samplePlan()
	plan.Errors = []scan.ScanError{{Path: "/home/u/Development/secret", Kind: scan.ErrPermission, Message: "permission denied"}}
	for _, args := range [][]string{{"scan", "--json"}, {"scan"}} {
		code, stdout, _ := runCLI(t, &fakeScanner{plan: plan}, args...)
		if code != ExitPermission {
			t.Errorf("%v: exit = %d, want %d", args, code, ExitPermission)
		}
		if !strings.Contains(stdout, "app-wt") || !strings.Contains(stdout, "/home/u/Development/secret") {
			t.Errorf("%v: partial results and error path expected:\n%s", args, stdout)
		}
	}
}

func TestNonPermissionErrorsExitZero(t *testing.T) {
	plan := samplePlan()
	plan.Errors = []scan.ScanError{{Path: "", Kind: scan.ErrOther, Message: "lsof: not found"}}
	if code, _, _ := runCLI(t, &fakeScanner{plan: plan}, "scan"); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
}

func TestTable(t *testing.T) {
	_, stdout, _ := runCLI(t, &fakeScanner{plan: samplePlan()}, "scan")
	for _, want := range []string{"VERDICT", "safe", "keep", "2.5 GB", "300.0 MB", "~/Development/app-wt", "aaaa", "Reclaimable (safe): 2.5 GB"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("table lacks %q:\n%s", want, stdout)
		}
	}
	if strings.Index(stdout, "app-wt") > strings.Index(stdout, "app/node_modules") {
		t.Errorf("safe candidates should be listed first:\n%s", stdout)
	}
}

func TestHumanBytes(t *testing.T) {
	tests := map[int64]string{0: "0 B", 999: "999 B", 1000: "1.0 kB", 1_500_000: "1.5 MB", 25_000_000_000: "25.0 GB", 3_000_000_000_000: "3.0 TB"}
	for in, want := range tests {
		if got := HumanBytes(in); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestScanJobsFlag(t *testing.T) {
	s := &fakeScanner{plan: samplePlan()}
	if code, _, _ := runCLI(t, s, "scan", "--jobs", "4"); code != ExitOK || s.got.Jobs != 4 {
		t.Fatalf("exit %d jobs %d", code, s.got.Jobs)
	}
	s = &fakeScanner{plan: samplePlan()}
	if runCLI(t, s, "scan"); s.got.Jobs != 0 {
		t.Fatalf("default jobs = %d, want 0 (auto)", s.got.Jobs)
	}
	for _, bad := range []string{"0", "-2", "many"} {
		if code, _, _ := runCLI(t, &fakeScanner{plan: samplePlan()}, "scan", "--jobs", bad); code != ExitUsage {
			t.Errorf("--jobs %s: exit %d", bad, code)
		}
	}
}

func TestScanTimingsGoToStderr(t *testing.T) {
	plan := samplePlan()
	plan.Timings = []scan.PhaseTiming{{Name: "walk", Duration: 1500 * time.Millisecond}, {Name: "sizing", Duration: 20 * time.Millisecond}}
	code, stdout, stderr := runCLI(t, &fakeScanner{plan: plan}, "scan", "--json", "--timings")
	if code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(stderr, "walk") || !strings.Contains(stderr, "1.5s") || !strings.Contains(stderr, "sizing") {
		t.Errorf("stderr = %q", stderr)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("stdout must stay a single JSON document: %v", err)
	}
	if _, _, stderr := runCLI(t, &fakeScanner{plan: plan}, "scan", "--json"); stderr != "" {
		t.Errorf("timings printed without --timings: %q", stderr)
	}
}

func TestScanProfileWritesCPUProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cpu.pprof")
	if code, _, stderr := runCLI(t, &fakeScanner{plan: samplePlan()}, "scan", "--profile", path); code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("profile not written: %v", err)
	}
	if code, _, _ := runCLI(t, &fakeScanner{plan: samplePlan()}, "scan", "--profile", "/nonexistent/dir/cpu.pprof"); code != ExitUsage {
		t.Errorf("unwritable profile path: exit %d", code)
	}
}

func TestScanPassesNvmDir(t *testing.T) {
	s := &fakeScanner{plan: samplePlan()}
	runCLI(t, s, "scan", "--json")
	if s.got.NvmDir != "/home/u/.nvm" {
		t.Fatalf("NvmDir = %q", s.got.NvmDir)
	}
}
