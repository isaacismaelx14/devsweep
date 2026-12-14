// Package cleanup is the domain: what a reclaimable candidate is and the pure
// rules that decide whether it is safe to reclaim. It performs no I/O.
package cleanup

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"time"
)

// Day is a convenience duration used by idle policies.
const Day = 24 * time.Hour

// Kind identifies what sort of junk a candidate is.
type Kind string

const (
	KindWorktree    Kind = "worktree"
	KindNodeModules Kind = "node_modules"
	KindCache       Kind = "cache"
	KindPnpmStore   Kind = "pnpm_store"
	KindNvmNode     Kind = "nvm_node"
)

// AllKinds lists every kind in a stable order.
var AllKinds = []Kind{KindWorktree, KindNodeModules, KindCache, KindPnpmStore, KindNvmNode}

// Verdict is the classifier's decision for a candidate.
type Verdict string

const (
	Safe        Verdict = "safe"
	Keep        Verdict = "keep"
	NeedsReview Verdict = "needs_review"
)

// Candidate is a path that could be reclaimed, with the decision and the facts behind it.
type Candidate struct {
	ID       string
	Kind     Kind
	Path     string
	Bytes    int64
	Reason   string
	Verdict  Verdict
	Evidence []string
	// Runner is the pnpm that prunes a safe pnpm_store candidate.
	Runner *PnpmRunner
}

// Decision is the output of a classification rule.
type Decision struct {
	Verdict  Verdict
	Reason   string
	Evidence []string
}

// NewID returns a stable identifier derived from kind and cleaned absolute path,
// so a later command can reference a candidate from a previous scan.
func NewID(kind Kind, absPath string) string {
	sum := sha256.Sum256([]byte(string(kind) + "\x00" + filepath.Clean(absPath)))
	return hex.EncodeToString(sum[:8])
}

// Process is a running process and its current working directory.
type Process struct {
	PID     int
	Command string
	Cwd     string
	// Exe is the executable's path, when known.
	Exe string
}

// ProcessesInside returns the processes whose cwd is dir or a descendant of it.
func ProcessesInside(dir string, procs []Process) []Process {
	dir = filepath.Clean(dir)
	prefix := dir + string(filepath.Separator)
	var inside []Process
	for _, p := range procs {
		cwd := filepath.Clean(p.Cwd)
		if cwd == dir || strings.HasPrefix(cwd, prefix) {
			inside = append(inside, p)
		}
	}
	return inside
}

// Usage is the unique on-disk size of a candidate.
type Usage struct {
	Bytes           int64
	HardlinkedFiles int
}

// Totals aggregates reclaimable (safe) bytes.
type Totals struct {
	ReclaimableBytes int64
	ByKind           map[Kind]int64
}

// Summarize sums the bytes of safe candidates. Every kind is present in ByKind.
func Summarize(cands []Candidate) Totals {
	t := Totals{ByKind: make(map[Kind]int64, len(AllKinds))}
	for _, k := range AllKinds {
		t.ByKind[k] = 0
	}
	for _, c := range cands {
		if c.Verdict != Safe {
			continue
		}
		t.ReclaimableBytes += c.Bytes
		t.ByKind[c.Kind] += c.Bytes
	}
	return t
}
