package cleanup

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Policy holds the idle thresholds used by the rules.
type Policy struct {
	// MinIdle applies to linked worktrees and their node_modules.
	MinIdle time.Duration
	// RepoMinIdle applies to node_modules owned by a main repo or a plain project.
	RepoMinIdle time.Duration
}

// DefaultPolicy is the v0.1 default: 3 days for worktrees, 14 days for main repos.
func DefaultPolicy() Policy { return Policy{MinIdle: 3 * Day, RepoMinIdle: 14 * Day} }

// Activity is the last moment something was known to happen, and where that came from.
type Activity struct {
	At     time.Time
	Source string
}

// StatusFacts summarize `git status` for a worktree.
type StatusFacts struct {
	Known        bool
	Err          string
	Dirty        int
	NewestChange time.Time
}

// ProcFacts summarize which processes have their cwd inside a path.
type ProcFacts struct {
	Known  bool
	Inside []Process
}

// LinkProblem describes a broken connection between a worktree and its main repo.
type LinkProblem string

const (
	LinkOK LinkProblem = ""
	// LinkGitDirMissing: the worktree's .git file points at a metadata dir that does not exist.
	LinkGitDirMissing LinkProblem = "gitdir_missing"
	// LinkBackLinkMismatch: the metadata dir exists but registers a different worktree path.
	LinkBackLinkMismatch LinkProblem = "backlink_mismatch"
	// LinkRegisteredPathMissing: the main repo registers a worktree path that no longer exists.
	LinkRegisteredPathMissing LinkProblem = "registered_path_missing"
)

// WorktreeFacts is everything the worktree rule needs to know.
type WorktreeFacts struct {
	Path     string
	MainRepo string
	GitDir   string
	Link     LinkProblem
	// RegisteredPath is the path the metadata registers, for LinkBackLinkMismatch.
	RegisteredPath string
	// RecoveredGitDir is a metadata dir matched to this worktree by gitdir content.
	RecoveredGitDir string
	Locked          bool
	LockReason      string
	Status          StatusFacts
	Procs           ProcFacts
	Activity        Activity
}

// ClassifyWorktree decides whether a linked worktree can be removed.
func ClassifyWorktree(f WorktreeFacts, p Policy, now time.Time) Decision {
	ev := activityEvidence(f.Activity, now)
	if f.Link != LinkOK {
		return Decision{Verdict: NeedsReview, Reason: "broken worktree link", Evidence: append(brokenLinkEvidence(f), ev...)}
	}
	if f.Locked {
		ev = append(ev, lockEvidence(f.LockReason))
	}
	ev = append(ev, statusEvidence(f.Status)...)
	ev = append(ev, procEvidence(f.Procs)...)

	switch {
	case f.Locked:
		return Decision{Keep, "worktree is locked", ev}
	case len(f.Procs.Inside) > 0:
		return Decision{Keep, "in use by a running process", ev}
	case !f.Status.Known:
		return Decision{NeedsReview, "could not read git status", ev}
	case f.Status.Dirty > 0:
		return Decision{Keep, "has uncommitted changes", ev}
	case f.Activity.At.IsZero():
		return Decision{NeedsReview, "last activity unknown", ev}
	case idle(f.Activity.At, now) < p.MinIdle:
		return Decision{Keep, fmt.Sprintf("recent activity (less than %d days idle)", days(p.MinIdle)), ev}
	case !f.Procs.Known:
		return Decision{NeedsReview, "could not verify running processes", ev}
	}
	return Decision{Safe, fmt.Sprintf("clean, unlocked, unused, idle %d days", days(idle(f.Activity.At, now))), ev}
}

// OwnerKind is what a node_modules directory belongs to.
type OwnerKind string

const (
	OwnerWorktree OwnerKind = "worktree"
	OwnerRepo     OwnerKind = "repo"
	OwnerPlain    OwnerKind = "project"
)

// NodeModulesFacts is everything the node_modules rule needs to know.
type NodeModulesFacts struct {
	Path        string
	Owner       string
	OwnerKind   OwnerKind
	OwnerBroken bool
	OwnerLocked bool
	Procs       ProcFacts
	// Activity is the owner's git activity (zero for plain projects).
	Activity Activity
	// ModTime is the node_modules directory mtime (changes on install).
	ModTime time.Time
	// NewestChange is the newest mtime among the owner's uncommitted files.
	NewestChange time.Time
}

// ClassifyNodeModules decides whether a node_modules directory can be removed.
// The latest of git activity, install time and uncommitted edits counts as last use.
func ClassifyNodeModules(f NodeModulesFacts, p Policy, now time.Time) Decision {
	threshold := p.RepoMinIdle
	if f.OwnerKind == OwnerWorktree {
		threshold = p.MinIdle
	}
	last := f.ModTime
	ev := []string{fmt.Sprintf("owner %s: %s", f.OwnerKind, f.Owner)}
	if !f.Activity.At.IsZero() {
		ev = append(ev, activityEvidence(f.Activity, now)...)
		last = latest(last, f.Activity.At)
	}
	if !f.ModTime.IsZero() {
		ev = append(ev, fmt.Sprintf("node_modules modified %s", f.ModTime.UTC().Format(time.RFC3339)))
	}
	if !f.NewestChange.IsZero() {
		ev = append(ev, fmt.Sprintf("newest uncommitted file modified %s", f.NewestChange.UTC().Format(time.RFC3339)))
		last = latest(last, f.NewestChange)
	}
	ev = append(ev, procEvidence(f.Procs)...)

	switch {
	case f.OwnerBroken:
		return Decision{NeedsReview, "owning worktree has a broken link", ev}
	case f.OwnerLocked:
		return Decision{Keep, "owning worktree is locked", ev}
	case len(f.Procs.Inside) > 0:
		return Decision{Keep, "owner in use by a running process", ev}
	case last.IsZero():
		return Decision{NeedsReview, "last activity unknown", ev}
	case idle(last, now) < threshold:
		return Decision{Keep, fmt.Sprintf("used within the last %d days", days(threshold)), ev}
	case !f.Procs.Known:
		return Decision{NeedsReview, "could not verify running processes", ev}
	}
	ev = append(ev, "regenerable: reinstall with the project's package manager")
	return Decision{Safe, fmt.Sprintf("owner idle %d days, not in use", days(idle(last, now))), ev}
}

// CacheSpec is a well-known tool cache location.
type CacheSpec struct {
	Tool string
	Path string
	// SizeUnknown marks caches whose reclaimable space cannot be estimated from disk
	// usage; they are reported with zero bytes and not walked.
	SizeUnknown bool
}

// KnownCaches lists the tool caches reported by v0.1, rooted at home.
func KnownCaches(home string) []CacheSpec {
	home = strings.TrimRight(home, "/")
	return []CacheSpec{
		{Tool: "npm", Path: home + "/.npm/_cacache"},
		{Tool: "bun", Path: home + "/.bun/install/cache"},
		{Tool: "xcode", Path: home + "/Library/Developer/Xcode/DerivedData"},
		{Tool: "homebrew", Path: home + "/Library/Caches/Homebrew"},
		{Tool: "uv", Path: home + "/.cache/uv"},
		{Tool: "pnpm", Path: home + "/Library/pnpm/store", SizeUnknown: true},
	}
}

var cacheHints = map[string][]string{
	"npm":      {"preferred cleanup: npm cache clean --force"},
	"bun":      {"preferred cleanup: bun pm cache rm"},
	"xcode":    {"Xcode rebuilds DerivedData on the next build; close Xcode first"},
	"homebrew": {"preferred cleanup: brew cleanup --prune=all"},
	"uv": {
		"a running uv process holds a lock on this cache; a forced clean breaks running uvx-based tools (e.g. MCP servers)",
		"preferred cleanup: uv cache clean (waits for the lock) or uv cache prune",
	},
	"pnpm": {
		"bytes not estimated: projects import packages from this store as APFS clones (nlink=1) or hardlinks, so disk usage says nothing about what a prune frees",
		"pnpm store prune removes only packages that no project references; actual reclaim is unknown and usually far smaller than the store",
		"preferred cleanup: pnpm store prune",
	},
}

// ClassifyCache classifies a tool cache. Caches are always regenerable. storeVersions
// lists versioned store directories (pnpm's v3, v10, ...) found inside the cache.
func ClassifyCache(c CacheSpec, storeVersions []string) Decision {
	ev := []string{fmt.Sprintf("%s cache; regenerated on demand", c.Tool)}
	ev = append(ev, cacheHints[c.Tool]...)
	if c.Tool == "pnpm" && len(storeVersions) > 0 {
		vs := append([]string{}, storeVersions...)
		sort.Slice(vs, func(i, j int) bool { return versionNumber(vs[i]) < versionNumber(vs[j]) })
		ev = append(ev,
			"store versions present: "+strings.Join(vs, ", "),
			"pnpm store prune only prunes the store version used by the installed pnpm (see `pnpm store path`); other versions are left untouched")
	}
	return Decision{Safe, c.Tool + " cache", ev}
}

// versionNumber parses "v10" as 10; anything else sorts last.
func versionNumber(v string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(v, "v"))
	if err != nil || !strings.HasPrefix(v, "v") {
		return int(^uint(0) >> 1)
	}
	return n
}

// IsStoreVersionDir reports whether name looks like a versioned store dir ("v10").
func IsStoreVersionDir(name string) bool {
	rest, ok := strings.CutPrefix(name, "v")
	if !ok || rest == "" {
		return false
	}
	_, err := strconv.Atoi(rest)
	return err == nil
}

// SizeEvidence explains how Bytes was computed.
func SizeEvidence(u Usage) []string {
	if u.Bytes == 0 && u.HardlinkedFiles == 0 {
		return nil
	}
	ev := []string{"bytes are unique allocated blocks; each inode is counted once across the scan"}
	if u.HardlinkedFiles > 0 {
		ev = append(ev, fmt.Sprintf("%d hardlinked files (e.g. pnpm); their space is freed only when every link is removed", u.HardlinkedFiles))
	}
	return append(ev, "APFS clones share blocks invisibly, so actual freed space may be lower")
}

func brokenLinkEvidence(f WorktreeFacts) []string {
	main := f.MainRepo
	if main == "" {
		main = "<main-repo>"
	}
	var ev []string
	switch f.Link {
	case LinkGitDirMissing:
		ev = append(ev, fmt.Sprintf(".git file points at %s, which does not exist (main repo moved or metadata pruned?)", f.GitDir))
		if f.MainRepo == "" {
			ev = append(ev, "no main repo in the scanned roots registers this worktree; locate it, then run: git -C <main-repo> worktree repair "+f.Path)
		} else {
			ev = append(ev, "run: git -C "+f.MainRepo+" worktree repair "+f.Path)
		}
	case LinkBackLinkMismatch:
		ev = append(ev,
			fmt.Sprintf("metadata %s registers %s instead of this worktree", f.GitDir, f.RegisteredPath),
			"git worktree prune would delete this worktree's metadata; repair before pruning",
			"run: git -C "+main+" worktree repair "+f.Path)
	case LinkRegisteredPathMissing:
		ev = append(ev,
			fmt.Sprintf("main repo %s registers this path, which no longer exists (metadata %s)", f.MainRepo, f.GitDir),
			fmt.Sprintf("if it was moved, run: git -C %s worktree repair <new-path>", main),
			fmt.Sprintf("if it was deleted, run: git -C %s worktree prune", main))
	}
	if f.RecoveredGitDir != "" {
		ev = append(ev, fmt.Sprintf("metadata %s was verified by gitdir content and read read-only", f.RecoveredGitDir))
		ev = append(ev, statusEvidence(f.Status)...)
	}
	return ev
}

func activityEvidence(a Activity, now time.Time) []string {
	if a.At.IsZero() {
		return []string{"last activity unknown"}
	}
	return []string{fmt.Sprintf("last activity %s from %s, idle %d days",
		a.At.UTC().Format(time.RFC3339), a.Source, days(idle(a.At, now)))}
}

func lockEvidence(reason string) string {
	if reason == "" {
		return "worktree is locked (git worktree lock)"
	}
	return "worktree is locked: " + reason
}

func statusEvidence(s StatusFacts) []string {
	switch {
	case s.Err != "":
		return []string{"git status failed: " + s.Err}
	case !s.Known:
		return nil
	case s.Dirty == 0:
		return []string{"working tree clean"}
	}
	return []string{fmt.Sprintf("%d uncommitted changes", s.Dirty)}
}

func procEvidence(p ProcFacts) []string {
	if !p.Known && len(p.Inside) == 0 {
		return []string{"could not list running processes"}
	}
	if len(p.Inside) == 0 {
		return []string{"no running process has its cwd inside"}
	}
	ev := make([]string, 0, len(p.Inside))
	for _, pr := range p.Inside {
		ev = append(ev, fmt.Sprintf("in use: pid %d (%s) cwd %s", pr.PID, pr.Command, pr.Cwd))
	}
	return ev
}

func idle(at, now time.Time) time.Duration {
	if now.Before(at) {
		return 0
	}
	return now.Sub(at)
}

func days(d time.Duration) int { return int(d / Day) }

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// cacheLockHolders names the executables that hold a tool's cache lock while running.
var cacheLockHolders = map[string][]string{
	"uv": {"uv", "uvx"},
}

// CacheUsesLock reports whether cleaning tool's cache waits on a lock held by the tool.
func CacheUsesLock(tool string) bool { return len(cacheLockHolders[tool]) > 0 }

// CacheBusy returns the processes that hold the cache lock of tool, matched by
// executable basename. Only tools whose cleanup waits on a lock are listed.
func CacheBusy(tool string, procs []Process) []Process {
	var busy []Process
	for _, p := range procs {
		base := p.Command
		if i := strings.LastIndexByte(base, '/'); i >= 0 {
			base = base[i+1:]
		}
		for _, name := range cacheLockHolders[tool] {
			if base == name {
				busy = append(busy, p)
				break
			}
		}
	}
	return busy
}
