package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/apply"
	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
)

// Applier runs apply. apply.Service satisfies it.
type Applier interface {
	Run(apply.Request, apply.Reporter) apply.Summary
}

func runApply(args []string, env Env) int {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	planPath := fs.String("plan", "", "")
	yes := fs.Bool("yes", false, "")
	asJSON := fs.Bool("json", false, "")
	allSafe := fs.Bool("all-safe", false, "")

	// IDs may appear before, between or after flags; the flag package stops at the
	// first positional argument, so parse repeatedly.
	var ids []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprint(env.Stdout, usage)
				return ExitOK
			}
			return usageError(env, err.Error())
		}
		if fs.NArg() == 0 {
			break
		}
		ids = append(ids, fs.Arg(0))
		args = fs.Args()[1:]
	}

	switch {
	case *planPath == "":
		return usageError(env, "apply requires --plan PATH (from `devsweep scan --json`)")
	case *allSafe && len(ids) > 0:
		return usageError(env, "pass candidate IDs or --all-safe, not both")
	case !*allSafe && len(ids) == 0:
		return usageError(env, "pass candidate IDs or --all-safe")
	}
	plan, err := readPlan(absPath(*planPath, env.Home, env.Cwd))
	if err != nil {
		return usageError(env, err.Error())
	}

	var rep apply.Reporter = &logReporter{w: env.Stdout, home: env.Home}
	if *asJSON {
		rep = &ndjsonReporter{enc: json.NewEncoder(env.Stdout), dryRun: !*yes}
	}
	sum := env.Applier.Run(apply.Request{
		Plan: plan, IDs: ids, AllSafe: *allSafe, Execute: *yes, Home: env.Home, NvmDir: env.NvmDir, Now: env.Now,
	}, rep)
	return applyExitCode(sum)
}

// applyExitCode: 4 (failed) > 3 (permission) > 2 (skipped) > 0.
func applyExitCode(s apply.Summary) int {
	switch {
	case s.Failed > 0:
		return ExitFailed
	case s.PermissionDenied > 0:
		return ExitPermission
	case s.Skipped > 0:
		return ExitSkipped
	}
	return ExitOK
}

func readPlan(path string) (scan.Plan, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return scan.Plan{}, fmt.Errorf("cannot read plan: %w", err)
	}
	var doc jsonPlan
	if err := json.Unmarshal(raw, &doc); err != nil {
		return scan.Plan{}, fmt.Errorf("invalid plan JSON: %w", err)
	}
	if doc.SchemaVersion != scan.SchemaVersion {
		return scan.Plan{}, fmt.Errorf("unsupported plan schema_version %d (want %d)", doc.SchemaVersion, scan.SchemaVersion)
	}
	policy := cleanup.DefaultPolicy()
	policy.MinIdle = time.Duration(doc.MinIdleDays) * cleanup.Day
	plan := scan.Plan{SchemaVersion: doc.SchemaVersion, Roots: doc.Roots, Policy: policy}
	plan.GeneratedAt, _ = time.Parse(time.RFC3339, doc.GeneratedAt)
	for _, c := range doc.Candidates {
		plan.Candidates = append(plan.Candidates, cleanup.Candidate{
			ID: c.ID, Kind: cleanup.Kind(c.Kind), Path: c.Path, Bytes: c.Bytes,
			Reason: c.Reason, Verdict: cleanup.Verdict(c.Verdict), Evidence: c.Evidence,
			Runner: fromJSONRunner(c.Runner),
		})
	}
	return plan, nil
}

type ndjsonReporter struct {
	enc    *json.Encoder
	dryRun bool
}

type startEvent struct {
	Event  string `json:"event"`
	Total  int    `json:"total"`
	DryRun bool   `json:"dry_run"`
}

type candidateEvent struct {
	Event      string `json:"event"`
	ID         string `json:"id"`
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	Reason     string `json:"reason"`
	FreedBytes int64  `json:"freed_bytes"`
}

type doneEvent struct {
	Event       string `json:"event"`
	Removed     int    `json:"removed"`
	WouldRemove int    `json:"would_remove"`
	Skipped     int    `json:"skipped"`
	Failed      int    `json:"failed"`
	FreedBytes  int64  `json:"freed_bytes"`
	DryRun      bool   `json:"dry_run"`
}

func (r *ndjsonReporter) Start(total int) {
	_ = r.enc.Encode(startEvent{Event: "start", Total: total, DryRun: r.dryRun})
}

func (r *ndjsonReporter) Candidate(o apply.Outcome) {
	_ = r.enc.Encode(candidateEvent{
		Event: "candidate", ID: o.ID, Path: o.Path, Kind: string(o.Kind),
		Status: string(o.Status), Reason: o.Reason, FreedBytes: o.FreedBytes,
	})
}

func (r *ndjsonReporter) Done(s apply.Summary) {
	_ = r.enc.Encode(doneEvent{
		Event: "done", Removed: s.Removed, WouldRemove: s.WouldRemove, Skipped: s.Skipped,
		Failed: s.Failed, FreedBytes: s.FreedBytes, DryRun: s.DryRun,
	})
}

type logReporter struct {
	w    io.Writer
	home string
}

func (r *logReporter) Start(total int) {}

func (r *logReporter) Candidate(o apply.Outcome) {
	fmt.Fprintf(r.w, "%-12s  %-12s  %9s  %s  (%s)\n", o.Status, o.Kind, HumanBytes(o.FreedBytes), tildePath(o.Path, r.home), o.Reason)
}

func (r *logReporter) Done(s apply.Summary) {
	if s.DryRun {
		fmt.Fprintf(r.w, "\nDry run: would remove %d, skipped %d; would free %s (planned unique bytes). Nothing was changed; re-run with --yes to apply.\n",
			s.WouldRemove, s.Skipped, HumanBytes(s.FreedBytes))
		return
	}
	fmt.Fprintf(r.w, "\nRemoved %d, skipped %d, failed %d; freed %s (planned unique bytes).\n",
		s.Removed, s.Skipped, s.Failed, HumanBytes(s.FreedBytes))
}
