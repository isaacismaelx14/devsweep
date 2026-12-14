package cleanup

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// StoreMinIdle is how long a pnpm store without a matching pnpm must go unwritten
// before it is suggested for review.
const StoreMinIdle = 30 * Day

// PnpmRunner is an installed pnpm that runs offline, and the store it reported.
type PnpmRunner struct {
	// Exec is the pnpm executable, or the corepack executable when Corepack is set.
	Exec     string
	Version  string
	Corepack bool
	// Active marks the pnpm found on PATH.
	Active bool
	// StorePath is what `store path` printed, run from the home directory.
	StorePath string
}

// Argv is the command line that runs this pnpm with args.
func (r PnpmRunner) Argv(args ...string) []string {
	argv := []string{r.Exec}
	if r.Corepack {
		argv = append(argv, "pnpm@"+r.Version)
	}
	return append(argv, args...)
}

// Env is the extra environment the runner needs. Corepack must never reach the
// network or prompt; pnpm must not switch itself to a version pinned elsewhere.
func (r PnpmRunner) Env() []string {
	env := []string{"npm_config_manage_package_manager_versions=false"}
	if r.Corepack {
		env = append(env, "COREPACK_ENABLE_NETWORK=0", "COREPACK_ENABLE_DOWNLOAD_PROMPT=0", "COREPACK_ENABLE_STRICT=0")
	}
	return env
}

func (r PnpmRunner) String() string {
	if r.Corepack {
		return fmt.Sprintf("%s pnpm@%s", r.Exec, r.Version)
	}
	return fmt.Sprintf("%s %s", r.Exec, r.Version)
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

// PnpmMajor parses the major version of a package.json packageManager field
// ("pnpm@10.33.0+sha512...").
func PnpmMajor(packageManager string) (int, bool) {
	v, ok := strings.CutPrefix(packageManager, "pnpm@")
	if !ok {
		return 0, false
	}
	major, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(major)
	if err != nil {
		return 0, false
	}
	return n, true
}

func majorOf(version string) (int, bool) { return PnpmMajor("pnpm@" + version) }

// versionLess compares dotted numeric versions; pre-release suffixes are ignored.
func versionLess(a, b string) bool {
	pa, pb := versionParts(a), versionParts(b)
	for i := range max(len(pa), len(pb)) {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func versionParts(v string) []int {
	v, _, _ = strings.Cut(v, "-")
	v, _, _ = strings.Cut(v, "+")
	var parts []int
	for _, p := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(p)
		parts = append(parts, n)
	}
	return parts
}

// MatchRunner picks the runner whose reported store path is storePath. Among several,
// the pnpm on PATH wins (the one the user actually runs), then the highest version,
// then a plain binary over corepack, then by path.
func MatchRunner(storePath string, runners []PnpmRunner) (PnpmRunner, bool) {
	storePath = filepath.Clean(storePath)
	var match []PnpmRunner
	for _, r := range runners {
		if filepath.Clean(r.StorePath) == storePath {
			match = append(match, r)
		}
	}
	if len(match) == 0 {
		return PnpmRunner{}, false
	}
	sort.SliceStable(match, func(i, j int) bool {
		a, b := match[i], match[j]
		if a.Active != b.Active {
			return a.Active
		}
		if a.Version != b.Version {
			return versionLess(b.Version, a.Version)
		}
		if a.Corepack != b.Corepack {
			return !a.Corepack
		}
		return a.Exec < b.Exec
	})
	return match[0], true
}

// StorePins counts, per store path, the pinned pnpm majors that map to it. The
// major-to-store mapping comes only from what discovered runners reported.
func StorePins(runners []PnpmRunner, pinnedMajors []int) map[string]int {
	storesOf := map[int]map[string]struct{}{}
	for _, r := range runners {
		m, ok := majorOf(r.Version)
		if !ok || r.StorePath == "" {
			continue
		}
		if storesOf[m] == nil {
			storesOf[m] = map[string]struct{}{}
		}
		storesOf[m][filepath.Clean(r.StorePath)] = struct{}{}
	}
	pins := map[string]int{}
	for _, m := range pinnedMajors {
		for s := range storesOf[m] {
			pins[s]++
		}
	}
	return pins
}

// PnpmStoreFacts is what is known about one store version directory.
type PnpmStoreFacts struct {
	Path    string
	Runners []PnpmRunner
	// LastWrite is the newest mtime inside the store (zero when unknown).
	LastWrite time.Time
	PinnedBy  int
}

// ClassifyPnpmStore decides what to do with a store version. Only pruning with the
// pnpm that owns the store can be safe; whole-store removal is never safe.
func ClassifyPnpmStore(f PnpmStoreFacts, now time.Time) (Decision, *PnpmRunner) {
	ev := []string{lastWriteEvidence(f.LastWrite, now), fmt.Sprintf("pinned by %d checkouts (repos and worktrees whose package.json packageManager major maps here through the discovered runners)", f.PinnedBy)}
	if r, ok := MatchRunner(f.Path, f.Runners); ok {
		ev = append(ev,
			fmt.Sprintf("runner: %s (its `store path` is this directory)", r),
			"action: "+strings.Join(r.Argv("store", "prune"), " ")+", run from the home directory",
			"reclaim unknown (APFS clones): bytes not estimated; prune removes only packages that no project references")
		// pnpm <= 10 decides "unreferenced" by link count; APFS clones have nlink=1, so
		// every package looks unused. Observed: pnpm 9 and 10 emptied v3 and v10 entirely.
		if m, ok := majorOf(r.Version); ok && m <= 10 {
			ev = append(ev, fmt.Sprintf("warning: pnpm %d prune may empty this store when node_modules are APFS clones; installed projects keep working, but the next pnpm install in the %d pinned checkouts re-downloads everything", m, f.PinnedBy))
		}
		return Decision{Safe, "prunable with pnpm " + r.Version, ev}, &r
	}
	idle := now.Sub(f.LastWrite)
	if f.PinnedBy == 0 && !f.LastWrite.IsZero() && idle >= StoreMinIdle {
		ev = append(ev,
			"no installed pnpm reports this store path, so it cannot be pruned",
			"if no project needs it, remove the whole store directory by hand; devsweep never deletes whole stores")
		return Decision{NeedsReview, fmt.Sprintf("no pnpm for this store; idle %d days", int(idle/Day)), ev}, nil
	}
	why := "last write unknown"
	switch {
	case f.PinnedBy > 0:
		why = fmt.Sprintf("pinned by %d checkouts", f.PinnedBy)
	case !f.LastWrite.IsZero():
		why = fmt.Sprintf("written %d days ago", int(idle/Day))
	}
	ev = append(ev, "no matching pnpm installed: no runner reports this store path, so it cannot be pruned")
	return Decision{Keep, "no matching pnpm installed; " + why, ev}, nil
}

func lastWriteEvidence(t, now time.Time) string {
	if t.IsZero() {
		return "last write unknown"
	}
	return fmt.Sprintf("last write %s (%d days ago, newest entry inside the store)", t.Format("2006-01-02"), int(now.Sub(t)/Day))
}
