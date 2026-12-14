package cleanup

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var nvmVersionDir = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// IsNvmVersionDir reports whether name is an nvm install dir name ("v20.19.4").
func IsNvmVersionDir(name string) bool { return nvmVersionDir.MatchString(name) }

// NvmAliases maps alias names to their file content: "default" -> "lts/*",
// "lts/*" -> "lts/jod", "lts/jod" -> "v22.23.1".
type NvmAliases map[string]string

type nodeVersion [3]int

// parseVersionParts parses "v20.19.4", "20.19" or "24" into its numeric parts.
func parseVersionParts(s string) ([]int, bool) {
	s = strings.TrimPrefix(s, "v")
	parts := strings.Split(s, ".")
	if s == "" || len(parts) > 3 {
		return nil, false
	}
	nums := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" || strings.ContainsAny(p, "+-") {
			return nil, false
		}
		nums[i] = n
	}
	return nums, true
}

func parseNodeVersion(s string) (nodeVersion, bool) {
	parts, ok := parseVersionParts(s)
	if !ok || len(parts) != 3 {
		return nodeVersion{}, false
	}
	return nodeVersion{parts[0], parts[1], parts[2]}, true
}

func (a nodeVersion) less(b nodeVersion) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// highestInstalled returns the highest installed version whose leading parts equal
// prefix (all installed versions when prefix is empty).
func highestInstalled(installed []string, prefix []int) (string, bool) {
	best, bestV, found := "", nodeVersion{}, false
	for _, name := range installed {
		v, ok := parseNodeVersion(name)
		if !ok {
			continue
		}
		match := true
		for i, p := range prefix {
			if v[i] != p {
				match = false
			}
		}
		if match && (!found || bestV.less(v)) {
			best, bestV, found = name, v, true
		}
	}
	return best, found
}

// ResolveNvmSpec resolves a version spec the way nvm does: aliases (including lts/*
// and lts/<name>) are followed, node/stable is the highest installed version, a full
// version must be installed exactly, and a partial one (24, 24.14) picks the highest
// installed match. It returns the install dir name, or false when nothing installed
// matches.
func ResolveNvmSpec(spec string, installed []string, aliases NvmAliases) (string, bool) {
	s := strings.TrimSpace(spec)
	for range 10 {
		switch s {
		case "":
			return "", false
		case "node", "stable":
			return highestInstalled(installed, nil)
		case "system", "iojs":
			return "", false
		}
		if target, ok := aliases[s]; ok {
			s = strings.TrimSpace(target)
			continue
		}
		parts, ok := parseVersionParts(s)
		if !ok {
			return "", false
		}
		if len(parts) == 3 {
			want := fmt.Sprintf("v%d.%d.%d", parts[0], parts[1], parts[2])
			for _, name := range installed {
				if name == want {
					return name, true
				}
			}
			return "", false
		}
		return highestInstalled(installed, parts)
	}
	return "", false // alias loop
}

// SatisfiesNodeRange evaluates a package.json engines.node range against version. It
// supports ||, space-separated comparators (>=, >, <=, <, =), x-ranges, ^ and ~;
// ok is false for anything else (hyphen ranges, tags).
func SatisfiesNodeRange(version, rng string) (satisfied, ok bool) {
	v, ok := parseNodeVersion(version)
	if !ok {
		return false, false
	}
	any := false
	for _, set := range strings.Split(rng, "||") {
		match, ok := satisfiesSet(v, set)
		if !ok {
			return false, false
		}
		any = any || match
	}
	return any, true
}

var operatorSpace = regexp.MustCompile(`(>=|<=|>|<|=|\^|~)\s+`)

func satisfiesSet(v nodeVersion, set string) (bool, bool) {
	fields := strings.Fields(operatorSpace.ReplaceAllString(strings.TrimSpace(set), "$1"))
	if len(fields) == 0 {
		return false, false
	}
	all := true
	for _, f := range fields {
		match, ok := satisfiesComparator(v, f)
		if !ok {
			return false, false
		}
		all = all && match
	}
	return all, true
}

func satisfiesComparator(v nodeVersion, c string) (bool, bool) {
	op := ""
	for _, o := range []string{">=", "<=", ">", "<", "=", "^", "~"} {
		if strings.HasPrefix(c, o) {
			op, c = o, strings.TrimPrefix(c, o)
			break
		}
	}
	c = strings.TrimPrefix(c, "v")
	var parts []int
	for _, p := range strings.Split(c, ".") {
		if p == "x" || p == "X" || p == "*" {
			break
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return false, false
		}
		parts = append(parts, n)
	}
	if len(parts) > 3 {
		return false, false
	}
	var lo nodeVersion
	copy(lo[:], parts)
	// hi is the exclusive upper bound of the partial version ("24" -> 25.0.0).
	hi, bounded := lo, len(parts) > 0
	if bounded && len(parts) < 3 {
		hi[len(parts)-1]++
		for i := len(parts); i < 3; i++ {
			hi[i] = 0
		}
	}
	between := func(a, b nodeVersion) bool { return !v.less(a) && v.less(b) }
	switch op {
	case "", "=":
		if len(parts) == 3 {
			return v == lo, true
		}
		return !bounded || between(lo, hi), true
	case ">=":
		return !v.less(lo), true
	case ">":
		if len(parts) < 3 {
			return bounded && !v.less(hi), true
		}
		return lo.less(v), true
	case "<":
		return v.less(lo), true
	case "<=":
		if len(parts) < 3 {
			return !bounded || v.less(hi), true
		}
		return !lo.less(v), true
	case "^":
		return between(lo, nodeVersion{lo[0] + 1, 0, 0}), bounded
	case "~":
		if len(parts) == 1 {
			return between(lo, nodeVersion{lo[0] + 1, 0, 0}), true
		}
		return between(lo, nodeVersion{lo[0], lo[1] + 1, 0}), bounded
	}
	return false, false
}

// NodeReferenceFiles lists the files, and the directories whose files, are searched
// for mentions of a Node install path (services, shell setup, MCP configs).
func NodeReferenceFiles(home string) (files, dirs []string) {
	home = strings.TrimRight(home, "/")
	files = []string{
		home + "/.zshrc", home + "/.zprofile", home + "/.bashrc", home + "/.profile", home + "/.claude.json",
		home + "/Library/Application Support/Claude/claude_desktop_config.json",
	}
	dirs = []string{home + "/Library/LaunchAgents", "/Library/LaunchAgents", "/Library/LaunchDaemons"}
	return files, dirs
}

// MentionsNodeVersion reports whether text contains the path segment
// "versions/node/<version>" ending at a path boundary.
func MentionsNodeVersion(text, version string) bool {
	needle := "versions/node/" + version
	for i := 0; ; {
		j := strings.Index(text[i:], needle)
		if j < 0 {
			return false
		}
		end := i + j + len(needle)
		if end == len(text) || !isVersionChar(text[end]) {
			return true
		}
		i = end
	}
}

func isVersionChar(b byte) bool { return b == '.' || (b >= '0' && b <= '9') }

// ProcessesExecutingInside returns the processes whose executable is inside dir.
func ProcessesExecutingInside(dir string, procs []Process) []Process {
	dir = filepath.Clean(dir)
	prefix := dir + string(filepath.Separator)
	var inside []Process
	for _, p := range procs {
		if p.Exe != "" && strings.HasPrefix(filepath.Clean(p.Exe), prefix) {
			inside = append(inside, p)
		}
	}
	return inside
}

// NvmNodeFacts is what is known about one nvm-installed Node version.
type NvmNodeFacts struct {
	Path    string
	Version string
	// Active: the node on PATH resolves inside this version.
	Active bool
	// Default is the default alias spec when it resolves to this version.
	Default string
	// Pins are the .nvmrc/.node-version files that resolve to this version.
	Pins []string
	// Procs.Inside are processes executing from inside this version.
	Procs ProcFacts
	// Mentions are files that reference this version's path.
	Mentions []string
	// PnpmStores are stores whose chosen pnpm runner lives in this version.
	PnpmStores []string
	// Globals are global packages other than npm and corepack.
	Globals                        []string
	EnginesSatisfied, EnginesTotal int
	// ATime is bin/node's access time: weak evidence only.
	ATime time.Time
	// Notes are scan-wide facts (unresolvable aliases, pins to missing versions).
	Notes []string
}

// ClassifyNvmNode keeps a version if anything still uses or references it. Access
// time never makes a version safe.
func ClassifyNvmNode(f NvmNodeFacts, now time.Time) Decision {
	var why, ev []string
	if f.Active {
		why = append(why, "active")
		ev = append(ev, "active: the node on PATH resolves inside this version")
	}
	if f.Default != "" {
		why = append(why, "default alias")
		ev = append(ev, fmt.Sprintf("target of the nvm default alias (%s)", f.Default))
	}
	if len(f.Pins) > 0 {
		why = append(why, fmt.Sprintf("pinned by %d files", len(f.Pins)))
		ev = append(ev, fmt.Sprintf("pinned by %d files: %s", len(f.Pins), listSome(f.Pins, 5)))
	}
	const shownProcs = 4
	for i, p := range f.Procs.Inside {
		if i == shownProcs && len(f.Procs.Inside) > shownProcs+1 {
			ev = append(ev, fmt.Sprintf("running: %d more processes", len(f.Procs.Inside)-shownProcs))
			break
		}
		ev = append(ev, fmt.Sprintf("running: pid %d (%s) executes %s", p.PID, p.Command, p.Exe))
	}
	if len(f.Procs.Inside) > 0 {
		why = append(why, fmt.Sprintf("%d running processes", len(f.Procs.Inside)))
	}
	for _, m := range f.Mentions {
		ev = append(ev, "referenced by "+m)
	}
	if len(f.Mentions) > 0 {
		why = append(why, fmt.Sprintf("referenced by %d files", len(f.Mentions)))
	}
	for _, s := range f.PnpmStores {
		ev = append(ev, "hosts the pnpm runner devsweep uses for "+s+"; removing it would leave that store without a runner")
	}
	if len(f.PnpmStores) > 0 {
		why = append(why, "hosts a pnpm runner")
	}
	ev = append(ev, nodeInfoEvidence(f, now)...)
	switch {
	case len(why) > 0:
		return Decision{Keep, "kept: " + strings.Join(why, "; "), ev}
	case !f.Procs.Known:
		return Decision{NeedsReview, "running processes unknown (lsof failed)", ev}
	}
	return Decision{Safe, "unused: not active, default, pinned, running, referenced or hosting a pnpm runner", ev}
}

func nodeInfoEvidence(f NvmNodeFacts, now time.Time) []string {
	var ev []string
	if len(f.Globals) > 0 {
		ev = append(ev, "global packages that disappear with it: "+strings.Join(f.Globals, ", "))
	} else {
		ev = append(ev, "no global packages besides npm and corepack")
	}
	if f.EnginesTotal > 0 {
		ev = append(ev, fmt.Sprintf("satisfies engines.node of %d of %d checkouts (informational)", f.EnginesSatisfied, f.EnginesTotal))
	}
	if !f.ATime.IsZero() {
		ev = append(ev, fmt.Sprintf("bin/node last accessed %s (%d days ago; weak signal: macOS updates atime lazily)", f.ATime.Format("2006-01-02"), int(now.Sub(f.ATime)/Day)))
	}
	return append(ev, f.Notes...)
}

func listSome(xs []string, n int) string {
	s := append([]string{}, xs...)
	sort.Strings(s)
	if len(s) <= n {
		return strings.Join(s, ", ")
	}
	return fmt.Sprintf("%s (+%d more)", strings.Join(s[:n], ", "), len(s)-n)
}
