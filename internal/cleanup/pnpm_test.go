package cleanup

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

const store = "/h/Library/pnpm/store"

func runner(exec, version, storePath string) PnpmRunner {
	return PnpmRunner{Exec: exec, Version: version, StorePath: storePath}
}

func TestPnpmMajor(t *testing.T) {
	for in, want := range map[string]int{
		"pnpm@10.33.0":                  10,
		"pnpm@9.15.0+sha512.76e2379760": 9,
		"pnpm@11.0.0-rc.1":              11,
	} {
		if got, ok := PnpmMajor(in); !ok || got != want {
			t.Errorf("PnpmMajor(%q) = %d, %v; want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "npm@10.0.0", "yarn@4.1.0", "pnpm@", "pnpm@x.1", "pnpm"} {
		if _, ok := PnpmMajor(in); ok {
			t.Errorf("PnpmMajor(%q) should not parse", in)
		}
	}
}

func TestRunnerArgvAndEnv(t *testing.T) {
	bin := runner("/n/bin/pnpm", "10.33.0", "")
	if got := bin.Argv("store", "prune"); !reflect.DeepEqual(got, []string{"/n/bin/pnpm", "store", "prune"}) {
		t.Errorf("binary argv = %q", got)
	}
	cp := PnpmRunner{Exec: "/usr/local/bin/corepack", Version: "9.15.0", Corepack: true}
	if got := cp.Argv("store", "prune"); !reflect.DeepEqual(got, []string{"/usr/local/bin/corepack", "pnpm@9.15.0", "store", "prune"}) {
		t.Errorf("corepack argv = %q", got)
	}
	env := cp.Env()
	for _, want := range []string{"COREPACK_ENABLE_NETWORK=0", "COREPACK_ENABLE_DOWNLOAD_PROMPT=0"} {
		if !contains(env, want) {
			t.Errorf("corepack env %q lacks %s", env, want)
		}
	}
	if contains(bin.Env(), "COREPACK_ENABLE_NETWORK=0") {
		t.Errorf("binary runner must not get corepack env: %q", bin.Env())
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func TestMatchRunnerUsesReportedStorePathNotVersion(t *testing.T) {
	// The 10.x runner reports v3: the reported path decides, never the version number.
	runners := []PnpmRunner{
		runner("/a/pnpm", "10.1.0", store+"/v3"),
		runner("/b/pnpm", "9.15.0", store+"/v10"),
	}
	got, ok := MatchRunner(store+"/v3", runners)
	if !ok || got.Exec != "/a/pnpm" {
		t.Fatalf("v3 runner = %+v, %v", got, ok)
	}
	if _, ok := MatchRunner(store+"/v11", runners); ok {
		t.Fatal("no runner reports v11")
	}
}

func TestMatchRunnerPrefersHighestVersionThenBinary(t *testing.T) {
	runners := []PnpmRunner{
		runner("/a/pnpm", "10.9.0", store+"/v10"),
		{Exec: "/c/corepack", Version: "10.33.0", Corepack: true, StorePath: store + "/v10"},
		runner("/b/pnpm", "10.33.0", store+"/v10"),
		runner("/d/pnpm", "10.32.1", store+"/v10/"),
	}
	got, _ := MatchRunner(store+"/v10", runners)
	if got.Exec != "/b/pnpm" {
		t.Fatalf("chose %+v, want the 10.33.0 binary over corepack 10.33.0", got)
	}
}

func TestStorePins(t *testing.T) {
	runners := []PnpmRunner{
		runner("/a/pnpm", "9.12.3", store+"/v3"),
		runner("/b/pnpm", "10.33.0", store+"/v10"),
		runner("/c/pnpm", "10.6.2", store+"/v10"),
		runner("/d/pnpm", "11.7.0", store+"/v11"),
	}
	got := StorePins(runners, []int{10, 10, 9, 11, 12, 10})
	want := map[string]int{store + "/v3": 1, store + "/v10": 3, store + "/v11": 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pins = %v, want %v", got, want)
	}
}

func TestClassifyPnpmStore(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	r10 := runner("/b/pnpm", "10.33.0", store+"/v10")
	cases := []struct {
		name    string
		f       PnpmStoreFacts
		verdict Verdict
		runner  bool
		ev      []string
	}{
		{"runner reports this store", PnpmStoreFacts{Path: store + "/v10", Runners: []PnpmRunner{r10}, LastWrite: now.Add(-2 * Day), PinnedBy: 20},
			Safe, true, []string{"runner: /b/pnpm 10.33.0", "pinned by 20 checkouts", "reclaim unknown (APFS clones)", "/b/pnpm store prune", "last write 2026-12-10"}},
		{"no runner, unpinned, idle", PnpmStoreFacts{Path: store + "/v3", Runners: []PnpmRunner{r10}, LastWrite: now.Add(-45 * Day)},
			NeedsReview, false, []string{"no installed pnpm reports this store path", "remove the whole store", "idle 45 days"}},
		{"no runner, pinned", PnpmStoreFacts{Path: store + "/v3", LastWrite: now.Add(-90 * Day), PinnedBy: 2},
			Keep, false, []string{"no matching pnpm installed", "pinned by 2 checkouts"}},
		{"no runner, recent", PnpmStoreFacts{Path: store + "/v3", LastWrite: now.Add(-10 * Day)},
			Keep, false, []string{"no matching pnpm installed", "written 10 days ago"}},
		{"no runner, last write unknown", PnpmStoreFacts{Path: store + "/v3"},
			Keep, false, []string{"no matching pnpm installed", "last write unknown"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, r := ClassifyPnpmStore(c.f, now)
			if d.Verdict != c.verdict || (r != nil) != c.runner {
				t.Fatalf("got %s runner=%v: %+v", d.Verdict, r, d)
			}
			for _, e := range c.ev {
				hasEvidence(t, append([]string{d.Reason}, d.Evidence...), e)
			}
		})
	}
}

// Observed on 2026-12-14: with APFS-cloned node_modules (nlink=1), pnpm 9 and 10
// prune emptied their stores entirely, while pnpm 11 tracks registered projects.
func TestClassifyPnpmStoreWarnsWhenOldPruneMayEmptyStore(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	const warning = "may empty this store"
	for _, c := range []struct {
		version string
		warn    bool
	}{{"9.15.0", true}, {"10.33.0", true}, {"11.7.0", false}, {"12.18.0", false}} {
		t.Run(c.version, func(t *testing.T) {
			r := runner("/b/pnpm", c.version, store+"/vX")
			d, _ := ClassifyPnpmStore(PnpmStoreFacts{Path: store + "/vX", Runners: []PnpmRunner{r}, LastWrite: now.Add(-Day), PinnedBy: 3}, now)
			got := false
			for _, e := range d.Evidence {
				if strings.Contains(e, warning) {
					got = true
				}
			}
			if got != c.warn {
				t.Fatalf("pnpm %s: warning=%v, want %v; evidence %q", c.version, got, c.warn, d.Evidence)
			}
			if c.warn {
				hasEvidence(t, d.Evidence, "next pnpm install in the 3 pinned checkouts re-downloads")
			}
		})
	}
}

func TestPnpmStoreIsAKind(t *testing.T) {
	if !reflect.DeepEqual(AllKinds, []Kind{KindWorktree, KindNodeModules, KindCache, KindPnpmStore, KindNvmNode}) {
		t.Fatalf("AllKinds = %v", AllKinds)
	}
}

func TestMatchRunnerPrefersTheActivePnpm(t *testing.T) {
	runners := []PnpmRunner{
		runner("/a/pnpm", "12.18.0", store+"/v11"),
		{Exec: "/b/pnpm", Version: "11.7.0", Active: true, StorePath: store + "/v11"},
	}
	if got, _ := MatchRunner(store+"/v11", runners); got.Exec != "/b/pnpm" {
		t.Fatalf("chose %+v, want the pnpm on PATH", got)
	}
}
