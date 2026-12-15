// Package cli is the driving adapter: argument parsing and output rendering.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/pprof"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
)

// Exit codes are part of the public contract.
const (
	ExitOK         = 0
	ExitUsage      = 1
	ExitSkipped    = 2
	ExitPermission = 3
	ExitFailed     = 4
)

// Scanner runs a scan. scan.Service satisfies it.
type Scanner interface {
	Run(scan.Options) scan.Plan
}

// Env carries everything the CLI needs from the outside world.
type Env struct {
	Home string
	Cwd  string
	// NvmDir is $NVM_DIR (default ~/.nvm).
	NvmDir  string
	Now     func() time.Time
	Scanner Scanner
	Applier Applier
	Stdout  io.Writer
	Stderr  io.Writer
	// Version is the build version ("dev" when empty).
	Version string
	// Updates is nil when self-update is not wired in.
	Updates Updates
	// StderrIsTTY and NoUpdateCheck gate the passive update notice.
	StderrIsTTY   bool
	NoUpdateCheck bool
}

const usage = `devsweep finds developer junk that is safe to reclaim.

Usage:
  devsweep scan [--root PATH ...] [--json] [--min-idle-days N]
  devsweep apply --plan PATH [--yes] [--json] (ID... | --all-safe)
  devsweep update [--check]
  devsweep version
  devsweep help

Flags for scan (read-only):
  --root PATH          directory to scan; repeatable (default ~/Development)
  --json               print a single JSON document (schema_version 1)
  --min-idle-days N    days a worktree must be idle to be safe (default 3)
  --jobs N             concurrent git/sizing workers (default: 2 x CPUs)
  --timings            print per-phase wall times to stderr
  --profile PATH       write a CPU profile (pprof) to PATH

Flags for apply (dry run unless --yes):
  --plan PATH          plan written by "devsweep scan --json"
  --all-safe           every candidate whose plan verdict is safe
  --yes                actually remove; without it nothing is changed
  --json               stream NDJSON events (start, candidate, done)

Flags for update:
  --check              only report whether a newer release exists
                       (set DEVSWEEP_NO_UPDATE_CHECK=1 to silence the occasional
                       "new version available" notice after scan)

update compares a download's sha256 with the release's checksums.txt, which
protects against corrupt or truncated downloads. It is served from the same
GitHub release over HTTPS and is not a signature.

Exit codes:
  scan:  0 ok, 1 usage error, 3 permission errors encountered (partial results printed)
  apply: 0 all handled, 1 usage error, 2 some skipped (state changed, no longer safe,
         unknown id), 3 permission error, 4 some failed during execution
  update: 0 ok (or updated by Homebrew or the app), 1 development build, 4 failed
`

// Run executes the CLI and returns the process exit code.
func Run(args []string, env Env) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, usage)
		return ExitUsage
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(env.Stdout, usage)
		return ExitOK
	case "scan":
		return runScan(args[1:], env)
	case "apply":
		return runApply(args[1:], env)
	case "update":
		return runUpdate(args[1:], env)
	case "version", "--version":
		return runVersion(env)
	}
	fmt.Fprintf(env.Stderr, "devsweep: unknown command %q\n\n%s", args[0], usage)
	return ExitUsage
}

type rootsFlag []string

func (r *rootsFlag) String() string { return strings.Join(*r, ",") }
func (r *rootsFlag) Set(v string) error {
	if strings.TrimSpace(v) == "" {
		return errors.New("must not be empty")
	}
	*r = append(*r, v)
	return nil
}

func runScan(args []string, env Env) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var roots rootsFlag
	fs.Var(&roots, "root", "")
	asJSON := fs.Bool("json", false, "")
	minIdle := fs.Int("min-idle-days", 3, "")
	jobs := fs.Int("jobs", 0, "")
	timings := fs.Bool("timings", false, "")
	profile := fs.String("profile", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(env.Stdout, usage)
			return ExitOK
		}
		return usageError(env, err.Error())
	}
	if fs.NArg() > 0 {
		return usageError(env, fmt.Sprintf("unexpected argument %q (use --root)", fs.Arg(0)))
	}
	if *minIdle < 0 {
		return usageError(env, "--min-idle-days must be >= 0")
	}
	jobsSet := false
	fs.Visit(func(f *flag.Flag) { jobsSet = jobsSet || f.Name == "jobs" })
	if jobsSet && *jobs < 1 {
		return usageError(env, "--jobs must be >= 1")
	}
	if *profile != "" {
		stop, err := startCPUProfile(absPath(*profile, env.Home, env.Cwd))
		if err != nil {
			return usageError(env, err.Error())
		}
		defer stop()
	}
	if len(roots) == 0 {
		roots = rootsFlag{filepath.Join(env.Home, "Development")}
	}
	resolved := make([]string, 0, len(roots))
	for _, r := range roots {
		resolved = append(resolved, absPath(r, env.Home, env.Cwd))
	}

	policy := cleanup.DefaultPolicy()
	policy.MinIdle = time.Duration(*minIdle) * cleanup.Day
	plan := env.Scanner.Run(scan.Options{Roots: resolved, Home: env.Home, NvmDir: env.NvmDir, Policy: policy, Now: env.Now(), Jobs: *jobs})
	if *timings {
		writeTimings(env.Stderr, plan.Timings)
	}

	if *asJSON {
		if err := writeJSON(env.Stdout, plan); err != nil {
			fmt.Fprintln(env.Stderr, "devsweep:", err)
		}
	} else {
		writeTable(env.Stdout, plan, env.Home)
		passiveNotice(env)
	}
	if plan.HasPermissionErrors() {
		return ExitPermission
	}
	return ExitOK
}

func usageError(env Env, msg string) int {
	fmt.Fprintf(env.Stderr, "devsweep: %s\n\n%s", msg, usage)
	return ExitUsage
}

func absPath(p, home, cwd string) string {
	if p == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(cwd, p)
}

type jsonPlan struct {
	SchemaVersion int             `json:"schema_version"`
	GeneratedAt   string          `json:"generated_at"`
	Roots         []string        `json:"roots"`
	MinIdleDays   int             `json:"min_idle_days"`
	Candidates    []jsonCandidate `json:"candidates"`
	Totals        jsonTotals      `json:"totals"`
	Errors        []jsonError     `json:"errors"`
}

type jsonCandidate struct {
	ID       string      `json:"id"`
	Kind     string      `json:"kind"`
	Path     string      `json:"path"`
	Bytes    int64       `json:"bytes"`
	Reason   string      `json:"reason"`
	Verdict  string      `json:"verdict"`
	Evidence []string    `json:"evidence"`
	Runner   *jsonRunner `json:"runner,omitempty"`
}

// jsonRunner is the pnpm that would prune a pnpm_store candidate.
type jsonRunner struct {
	Exec      string `json:"exec"`
	Version   string `json:"version"`
	Corepack  bool   `json:"corepack"`
	Active    bool   `json:"active"`
	StorePath string `json:"store_path"`
}

func toJSONRunner(r *cleanup.PnpmRunner) *jsonRunner {
	if r == nil {
		return nil
	}
	return &jsonRunner{Exec: r.Exec, Version: r.Version, Corepack: r.Corepack, Active: r.Active, StorePath: r.StorePath}
}

func fromJSONRunner(r *jsonRunner) *cleanup.PnpmRunner {
	if r == nil {
		return nil
	}
	return &cleanup.PnpmRunner{Exec: r.Exec, Version: r.Version, Corepack: r.Corepack, Active: r.Active, StorePath: r.StorePath}
}

type jsonTotals struct {
	ReclaimableBytes int64            `json:"reclaimable_bytes"`
	ByKind           map[string]int64 `json:"by_kind"`
}

type jsonError struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func writeJSON(w io.Writer, p scan.Plan) error {
	doc := jsonPlan{
		SchemaVersion: p.SchemaVersion,
		GeneratedAt:   p.GeneratedAt.UTC().Format(time.RFC3339),
		Roots:         append([]string{}, p.Roots...),
		MinIdleDays:   int(p.Policy.MinIdle / cleanup.Day),
		Candidates:    make([]jsonCandidate, 0, len(p.Candidates)),
		Totals:        jsonTotals{ReclaimableBytes: p.Totals.ReclaimableBytes, ByKind: map[string]int64{}},
		Errors:        make([]jsonError, 0, len(p.Errors)),
	}
	for _, c := range p.Candidates {
		doc.Candidates = append(doc.Candidates, jsonCandidate{
			ID: c.ID, Kind: string(c.Kind), Path: c.Path, Bytes: c.Bytes,
			Reason: c.Reason, Verdict: string(c.Verdict), Evidence: append([]string{}, c.Evidence...),
			Runner: toJSONRunner(c.Runner),
		})
	}
	for _, k := range cleanup.AllKinds {
		doc.Totals.ByKind[string(k)] = p.Totals.ByKind[k]
	}
	for _, e := range p.Errors {
		doc.Errors = append(doc.Errors, jsonError{Path: e.Path, Kind: string(e.Kind), Message: e.Message})
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

var verdictRank = map[cleanup.Verdict]int{cleanup.Safe: 0, cleanup.NeedsReview: 1, cleanup.Keep: 2}

func writeTable(w io.Writer, p scan.Plan, home string) {
	cands := append([]cleanup.Candidate{}, p.Candidates...)
	sort.SliceStable(cands, func(i, j int) bool {
		if ri, rj := verdictRank[cands[i].Verdict], verdictRank[cands[j].Verdict]; ri != rj {
			return ri < rj
		}
		return cands[i].Bytes > cands[j].Bytes
	})
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "VERDICT\tKIND\tSIZE\tID\tPATH\tREASON")
	for _, c := range cands {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", c.Verdict, c.Kind, HumanBytes(c.Bytes), c.ID, tildePath(c.Path, home), c.Reason)
	}
	_ = tw.Flush()

	parts := make([]string, 0, len(cleanup.AllKinds))
	for _, k := range cleanup.AllKinds {
		parts = append(parts, fmt.Sprintf("%s %s", k, HumanBytes(p.Totals.ByKind[k])))
	}
	fmt.Fprintf(w, "\nReclaimable (safe): %s  [%s]\n", HumanBytes(p.Totals.ReclaimableBytes), strings.Join(parts, ", "))
	if len(p.Errors) > 0 {
		fmt.Fprintf(w, "\n%d paths could not be read:\n", len(p.Errors))
		for _, e := range p.Errors {
			fmt.Fprintf(w, "  [%s] %s: %s\n", e.Kind, e.Path, e.Message)
		}
	}
	fmt.Fprintln(w, "\nNothing was modified. Use --json for evidence per candidate.")
}

func tildePath(p, home string) string {
	if home != "" {
		if rest, ok := strings.CutPrefix(p, strings.TrimSuffix(home, "/")+"/"); ok {
			return "~/" + rest
		}
	}
	return p
}

// HumanBytes formats bytes with decimal units, as Finder does.
func HumanBytes(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"kB", "MB", "GB", "TB", "PB"}
	v := float64(n)
	i := -1
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func startCPUProfile(path string) (func(), error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("cannot create profile: %w", err)
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("cannot start profile: %w", err)
	}
	return func() {
		pprof.StopCPUProfile()
		_ = f.Close()
	}, nil
}

func writeTimings(w io.Writer, phases []scan.PhaseTiming) {
	var total time.Duration
	for _, p := range phases {
		fmt.Fprintf(w, "timing %-8s %s\n", p.Name, p.Duration.Round(time.Millisecond))
		total += p.Duration
	}
	fmt.Fprintf(w, "timing %-8s %s\n", "total", total.Round(time.Millisecond))
}
