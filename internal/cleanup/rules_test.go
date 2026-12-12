package cleanup

import (
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

func daysAgo(d int) time.Time { return now.Add(-time.Duration(d) * 24 * time.Hour) }

func policy() Policy { return Policy{MinIdle: 3 * Day, RepoMinIdle: 14 * Day} }

func noProcs() ProcFacts { return ProcFacts{Known: true} }

func cleanStatus() StatusFacts { return StatusFacts{Known: true} }

func idleWorktree() WorktreeFacts {
	return WorktreeFacts{
		Path:     "/dev/repo-wt",
		MainRepo: "/dev/repo",
		Activity: Activity{At: daysAgo(10), Source: "logs/HEAD"},
		Status:   cleanStatus(),
		Procs:    noProcs(),
	}
}

func hasEvidence(t *testing.T, ev []string, substr string) {
	t.Helper()
	for _, e := range ev {
		if strings.Contains(e, substr) {
			return
		}
	}
	t.Errorf("evidence %q does not mention %q", ev, substr)
}

func TestClassifyWorktree(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(*WorktreeFacts)
		want        Verdict
		reason      string
		evidenceHas []string
	}{
		{
			name:        "clean unlocked idle and unused is safe",
			mutate:      func(*WorktreeFacts) {},
			want:        Safe,
			evidenceHas: []string{"idle 10 days", "logs/HEAD", "working tree clean", "no running process"},
		},
		{
			name:   "exactly min idle days is safe",
			mutate: func(f *WorktreeFacts) { f.Activity.At = daysAgo(3) },
			want:   Safe,
		},
		{
			name:   "uncommitted changes keep the worktree",
			mutate: func(f *WorktreeFacts) { f.Status.Dirty = 4 },
			want:   Keep, reason: "uncommitted",
			evidenceHas: []string{"4 uncommitted changes"},
		},
		{
			name:        "locked worktree is kept",
			mutate:      func(f *WorktreeFacts) { f.Locked = true; f.LockReason = "on usb drive" },
			want:        Keep,
			reason:      "locked",
			evidenceHas: []string{"on usb drive"},
		},
		{
			name: "process cwd inside keeps the worktree",
			mutate: func(f *WorktreeFacts) {
				f.Procs.Inside = []Process{{PID: 42, Command: "node", Cwd: "/dev/repo-wt/app"}}
			},
			want:        Keep,
			reason:      "in use",
			evidenceHas: []string{"pid 42 (node)"},
		},
		{
			name:        "recent activity keeps the worktree",
			mutate:      func(f *WorktreeFacts) { f.Activity.At = daysAgo(1) },
			want:        Keep,
			reason:      "recent",
			evidenceHas: []string{"idle 1 days"},
		},
		{
			name:   "unknown activity needs review",
			mutate: func(f *WorktreeFacts) { f.Activity = Activity{} },
			want:   NeedsReview,
			reason: "last activity unknown",
		},
		{
			name:        "git status failure needs review",
			mutate:      func(f *WorktreeFacts) { f.Status = StatusFacts{Err: "exit status 128"} },
			want:        NeedsReview,
			reason:      "git status",
			evidenceHas: []string{"exit status 128"},
		},
		{
			name:        "unknown processes prevent safe",
			mutate:      func(f *WorktreeFacts) { f.Procs = ProcFacts{Known: false} },
			want:        NeedsReview,
			reason:      "running processes",
			evidenceHas: []string{"could not list"},
		},
		{
			name: "missing gitdir is a broken link with repair hint",
			mutate: func(f *WorktreeFacts) {
				f.Link = LinkGitDirMissing
				f.GitDir = "/old/repo/.git/worktrees/repo-wt"
				f.Status = StatusFacts{}
			},
			want:        NeedsReview,
			reason:      "broken",
			evidenceHas: []string{"/old/repo/.git/worktrees/repo-wt", "git -C /dev/repo worktree repair /dev/repo-wt"},
		},
		{
			name: "missing gitdir without known main still suggests repair",
			mutate: func(f *WorktreeFacts) {
				f.Link = LinkGitDirMissing
				f.MainRepo = ""
			},
			want:        NeedsReview,
			evidenceHas: []string{"worktree repair /dev/repo-wt"},
		},
		{
			name: "recovered metadata is reported but stays needs review",
			mutate: func(f *WorktreeFacts) {
				f.Link = LinkGitDirMissing
				f.RecoveredGitDir = "/dev/repo/.git/worktrees/repo-wt1"
			},
			want:        NeedsReview,
			evidenceHas: []string{"/dev/repo/.git/worktrees/repo-wt1", "verified"},
		},
		{
			name: "back link mismatch warns about prune",
			mutate: func(f *WorktreeFacts) {
				f.Link = LinkBackLinkMismatch
				f.RegisteredPath = "/elsewhere/repo-wt"
			},
			want:        NeedsReview,
			evidenceHas: []string{"/elsewhere/repo-wt", "prune", "worktree repair /dev/repo-wt"},
		},
		{
			name: "registered path missing suggests repair or prune",
			mutate: func(f *WorktreeFacts) {
				f.Link = LinkRegisteredPathMissing
			},
			want:        NeedsReview,
			evidenceHas: []string{"no longer exists", "worktree repair", "worktree prune"},
		},
		{
			name: "broken link wins over locked and dirty",
			mutate: func(f *WorktreeFacts) {
				f.Link = LinkGitDirMissing
				f.Locked = true
				f.Status.Dirty = 2
			},
			want: NeedsReview,
		},
		{
			name: "locked wins over in use",
			mutate: func(f *WorktreeFacts) {
				f.Locked = true
				f.Procs.Inside = []Process{{PID: 1}}
			},
			want:   Keep,
			reason: "locked",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := idleWorktree()
			tt.mutate(&f)
			got := ClassifyWorktree(f, policy(), now)
			if got.Verdict != tt.want {
				t.Fatalf("verdict = %s, want %s (reason %q, evidence %q)", got.Verdict, tt.want, got.Reason, got.Evidence)
			}
			if tt.reason != "" && !strings.Contains(got.Reason, tt.reason) {
				t.Errorf("reason = %q, want it to mention %q", got.Reason, tt.reason)
			}
			for _, e := range tt.evidenceHas {
				hasEvidence(t, got.Evidence, e)
			}
		})
	}
}

func idleNodeModules(owner OwnerKind) NodeModulesFacts {
	return NodeModulesFacts{
		Path:      "/dev/repo/node_modules",
		Owner:     "/dev/repo",
		OwnerKind: owner,
		Activity:  Activity{At: daysAgo(30), Source: "logs/HEAD"},
		ModTime:   daysAgo(30),
		Procs:     noProcs(),
	}
}

func TestClassifyNodeModules(t *testing.T) {
	tests := []struct {
		name        string
		owner       OwnerKind
		mutate      func(*NodeModulesFacts)
		want        Verdict
		reason      string
		evidenceHas []string
	}{
		{name: "main repo idle 30 days is safe", owner: OwnerRepo, mutate: func(*NodeModulesFacts) {}, want: Safe,
			evidenceHas: []string{"reinstall"}},
		{name: "main repo idle 13 days is kept", owner: OwnerRepo,
			mutate: func(f *NodeModulesFacts) { f.Activity.At = daysAgo(13); f.ModTime = daysAgo(13) },
			want:   Keep, reason: "14"},
		{name: "main repo idle exactly 14 days is safe", owner: OwnerRepo,
			mutate: func(f *NodeModulesFacts) { f.Activity.At = daysAgo(14); f.ModTime = daysAgo(14) },
			want:   Safe},
		{name: "plain project uses the 14 day rule", owner: OwnerPlain,
			mutate: func(f *NodeModulesFacts) { f.Activity = Activity{}; f.ModTime = daysAgo(5) },
			want:   Keep},
		{name: "worktree uses min idle days", owner: OwnerWorktree,
			mutate: func(f *NodeModulesFacts) { f.Activity.At = daysAgo(5); f.ModTime = daysAgo(5) },
			want:   Safe},
		{name: "recent install keeps it even if repo is idle", owner: OwnerRepo,
			mutate: func(f *NodeModulesFacts) { f.ModTime = daysAgo(2) },
			want:   Keep, evidenceHas: []string{"node_modules modified"}},
		{name: "recent uncommitted edits keep it", owner: OwnerWorktree,
			mutate: func(f *NodeModulesFacts) { f.NewestChange = daysAgo(1) },
			want:   Keep, evidenceHas: []string{"uncommitted file modified"}},
		{name: "process inside owner keeps it", owner: OwnerRepo,
			mutate: func(f *NodeModulesFacts) { f.Procs.Inside = []Process{{PID: 7, Command: "vite"}} },
			want:   Keep, reason: "in use", evidenceHas: []string{"pid 7 (vite)"}},
		{name: "unknown processes need review", owner: OwnerRepo,
			mutate: func(f *NodeModulesFacts) { f.Procs = ProcFacts{} },
			want:   NeedsReview},
		{name: "locked worktree owner keeps it", owner: OwnerWorktree,
			mutate: func(f *NodeModulesFacts) { f.OwnerLocked = true },
			want:   Keep, reason: "locked"},
		{name: "broken worktree owner needs review", owner: OwnerWorktree,
			mutate: func(f *NodeModulesFacts) { f.OwnerBroken = true },
			want:   NeedsReview, reason: "broken"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := idleNodeModules(tt.owner)
			tt.mutate(&f)
			got := ClassifyNodeModules(f, policy(), now)
			if got.Verdict != tt.want {
				t.Fatalf("verdict = %s, want %s (reason %q, evidence %q)", got.Verdict, tt.want, got.Reason, got.Evidence)
			}
			if tt.reason != "" && !strings.Contains(got.Reason, tt.reason) {
				t.Errorf("reason = %q, want it to mention %q", got.Reason, tt.reason)
			}
			for _, e := range tt.evidenceHas {
				hasEvidence(t, got.Evidence, e)
			}
		})
	}
}

func TestClassifyCache(t *testing.T) {
	for _, c := range KnownCaches("/home/u") {
		t.Run(c.Tool, func(t *testing.T) {
			got := ClassifyCache(c, nil)
			if got.Verdict != Safe {
				t.Fatalf("verdict = %s, want safe", got.Verdict)
			}
			if len(got.Evidence) == 0 {
				t.Fatal("expected evidence")
			}
		})
	}
}

func TestClassifyCacheUVWarnsAboutLock(t *testing.T) {
	got := ClassifyCache(CacheSpec{Tool: "uv", Path: "/home/u/.cache/uv"}, nil)
	hasEvidence(t, got.Evidence, "lock")
	hasEvidence(t, got.Evidence, "uvx")
}

func TestKnownCaches(t *testing.T) {
	want := []string{
		"/home/u/.npm/_cacache",
		"/home/u/.bun/install/cache",
		"/home/u/Library/Developer/Xcode/DerivedData",
		"/home/u/Library/Caches/Homebrew",
		"/home/u/.cache/uv",
		"/home/u/Library/pnpm/store",
	}
	got := KnownCaches("/home/u")
	if len(got) != len(want) {
		t.Fatalf("got %d caches, want %d", len(got), len(want))
	}
	for i, c := range got {
		if c.Path != want[i] {
			t.Errorf("cache %d = %s, want %s", i, c.Path, want[i])
		}
	}
}

func TestProcessesInside(t *testing.T) {
	procs := []Process{
		{PID: 1, Cwd: "/dev/repo"},
		{PID: 2, Cwd: "/dev/repo/sub"},
		{PID: 3, Cwd: "/dev/repo-other"},
		{PID: 4, Cwd: "/dev"},
	}
	got := ProcessesInside("/dev/repo", procs)
	if len(got) != 2 || got[0].PID != 1 || got[1].PID != 2 {
		t.Fatalf("got %+v, want pids 1 and 2 (sibling prefix must not match)", got)
	}
	if got := ProcessesInside("/dev/repo/", procs); len(got) != 2 {
		t.Fatalf("trailing slash: got %+v", got)
	}
}

func TestNewIDIsStableAndDistinct(t *testing.T) {
	a := NewID(KindWorktree, "/dev/x")
	if a != NewID(KindWorktree, "/dev/x/") {
		t.Error("ID must be stable for the same cleaned path")
	}
	if a == NewID(KindNodeModules, "/dev/x") {
		t.Error("ID must depend on kind")
	}
	if a == NewID(KindWorktree, "/dev/y") {
		t.Error("ID must depend on path")
	}
	if len(a) != 16 {
		t.Errorf("ID length = %d, want 16", len(a))
	}
}

func TestSizeEvidence(t *testing.T) {
	ev := SizeEvidence(Usage{Bytes: 4096, HardlinkedFiles: 3})
	hasEvidence(t, ev, "3 hardlinked files")
	hasEvidence(t, ev, "APFS")
	if ev := SizeEvidence(Usage{}); len(ev) != 0 {
		t.Errorf("empty usage should produce no evidence, got %q", ev)
	}
}

func TestSummarizeCountsOnlySafe(t *testing.T) {
	cands := []Candidate{
		{Kind: KindWorktree, Verdict: Safe, Bytes: 100},
		{Kind: KindWorktree, Verdict: Keep, Bytes: 1000},
		{Kind: KindNodeModules, Verdict: Safe, Bytes: 50},
		{Kind: KindCache, Verdict: NeedsReview, Bytes: 7},
	}
	got := Summarize(cands)
	if got.ReclaimableBytes != 150 {
		t.Errorf("reclaimable = %d, want 150", got.ReclaimableBytes)
	}
	if got.ByKind[KindWorktree] != 100 || got.ByKind[KindNodeModules] != 50 {
		t.Errorf("by kind = %v", got.ByKind)
	}
	if v, ok := got.ByKind[KindCache]; !ok || v != 0 {
		t.Errorf("every kind must be present for a stable contract: %v", got.ByKind)
	}
}

func TestOnlyPnpmStoreHasUnknownSize(t *testing.T) {
	for _, c := range KnownCaches("/home/u") {
		if c.SizeUnknown != (c.Tool == "pnpm") {
			t.Errorf("%s: SizeUnknown = %v", c.Tool, c.SizeUnknown)
		}
	}
}

func TestPnpmStoreEvidenceIsHonest(t *testing.T) {
	got := ClassifyCache(CacheSpec{Tool: "pnpm", Path: "/home/u/Library/pnpm/store", SizeUnknown: true}, []string{"v11", "v3", "v10"})
	if got.Verdict != Safe {
		t.Fatalf("verdict = %s", got.Verdict)
	}
	hasEvidence(t, got.Evidence, "not estimated")
	hasEvidence(t, got.Evidence, "APFS clones")
	hasEvidence(t, got.Evidence, "store versions present: v3, v10, v11")
	hasEvidence(t, got.Evidence, "only prunes the store version used by the installed pnpm")
	if none := ClassifyCache(CacheSpec{Tool: "pnpm", SizeUnknown: true}, nil); len(none.Evidence) == 0 {
		t.Fatal("expected evidence without versions too")
	}
}

func TestIsStoreVersionDir(t *testing.T) {
	for name, want := range map[string]bool{"v3": true, "v10": true, "v": false, "vX": false, "files": false, "3": false, "v1.2": false} {
		if got := IsStoreVersionDir(name); got != want {
			t.Errorf("IsStoreVersionDir(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestCacheBusy(t *testing.T) {
	procs := []Process{{PID: 1, Command: "zsh"}, {PID: 2, Command: "uvx"}, {PID: 3, Command: "/opt/homebrew/bin/uv"}, {PID: 4, Command: "uvicorn"}}
	got := CacheBusy("uv", procs)
	if len(got) != 2 || got[0].PID != 2 || got[1].PID != 3 {
		t.Fatalf("busy = %+v, want uvx and uv (not uvicorn)", got)
	}
	if got := CacheBusy("npm", procs); len(got) != 0 {
		t.Fatalf("only uv holds a cache lock: %+v", got)
	}
	if got := CacheBusy("uv", []Process{{PID: 9, Command: "node"}}); len(got) != 0 {
		t.Fatalf("busy = %+v", got)
	}
}

func TestCacheUsesLock(t *testing.T) {
	for _, c := range KnownCaches("/h") {
		if got := CacheUsesLock(c.Tool); got != (c.Tool == "uv") {
			t.Errorf("%s: CacheUsesLock = %v", c.Tool, got)
		}
	}
}
