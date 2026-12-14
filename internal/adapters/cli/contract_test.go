package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/apply"
	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
)

// The golden files in contract/fixtures are shared with the macOS app (and any
// future client). These tests prove that the CLI's real encoders produce exactly
// those documents, so a client tested against the fixtures speaks to the CLI.

const fixturesDir = "../../../contract/fixtures"

func fixtureFiles(t *testing.T, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(fixturesDir, pattern))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no fixtures match %s", pattern)
	}
	return files
}

func strictDecode(t *testing.T, raw []byte, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("fixture does not match the Go contract types: %v", err)
	}
}

func generic(t *testing.T, raw []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestContractPlanFixturesMatchEncoder(t *testing.T) {
	for _, path := range fixtureFiles(t, "plan*.json") {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var doc jsonPlan
			strictDecode(t, raw, &doc)

			generated, err := time.Parse(time.RFC3339, doc.GeneratedAt)
			if err != nil {
				t.Fatalf("generated_at: %v", err)
			}
			policy := cleanup.DefaultPolicy()
			policy.MinIdle = time.Duration(doc.MinIdleDays) * cleanup.Day
			plan := scan.Plan{SchemaVersion: doc.SchemaVersion, GeneratedAt: generated, Roots: doc.Roots, Policy: policy}
			for _, c := range doc.Candidates {
				if want := cleanup.NewID(cleanup.Kind(c.Kind), c.Path); c.ID != want {
					t.Errorf("%s: id %s, want %s", c.Path, c.ID, want)
				}
				plan.Candidates = append(plan.Candidates, cleanup.Candidate{
					ID: c.ID, Kind: cleanup.Kind(c.Kind), Path: c.Path, Bytes: c.Bytes, Reason: c.Reason,
					Verdict: cleanup.Verdict(c.Verdict), Evidence: c.Evidence, Runner: fromJSONRunner(c.Runner),
				})
			}
			// Totals are recomputed by the domain, so the fixture must agree with Summarize.
			plan.Totals = cleanup.Summarize(plan.Candidates)
			for _, e := range doc.Errors {
				plan.Errors = append(plan.Errors, scan.ScanError{Path: e.Path, Kind: scan.ErrorKind(e.Kind), Message: e.Message})
			}

			var out bytes.Buffer
			if err := writeJSON(&out, plan); err != nil {
				t.Fatal(err)
			}
			if got, want := generic(t, out.Bytes()), generic(t, raw); !reflect.DeepEqual(got, want) {
				t.Errorf("encoder output differs from fixture\n got: %s\nwant: %s", out.String(), raw)
			}
		})
	}
}

func TestContractApplyFixturesMatchEncoder(t *testing.T) {
	for _, path := range fixtureFiles(t, "apply-*.ndjson") {
		t.Run(filepath.Base(path), func(t *testing.T) {
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()

			var want []string
			var out bytes.Buffer
			rep := &ndjsonReporter{enc: json.NewEncoder(&out)}
			counts := map[string]int{}
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
			for sc.Scan() {
				line := sc.Bytes()
				want = append(want, string(line))
				var head struct {
					Event string `json:"event"`
				}
				if err := json.Unmarshal(line, &head); err != nil {
					t.Fatal(err)
				}
				switch head.Event {
				case "start":
					var e startEvent
					strictDecode(t, line, &e)
					rep.dryRun = e.DryRun
					rep.Start(e.Total)
				case "candidate":
					var e candidateEvent
					strictDecode(t, line, &e)
					counts[e.Status]++
					rep.Candidate(apply.Outcome{ID: e.ID, Path: e.Path, Kind: cleanup.Kind(e.Kind),
						Status: apply.Status(e.Status), Reason: e.Reason, FreedBytes: e.FreedBytes})
				case "done":
					var e doneEvent
					strictDecode(t, line, &e)
					if e.Removed != counts["removed"] || e.WouldRemove != counts["would_remove"] ||
						e.Skipped != counts["skipped"] || e.Failed != counts["failed"] {
						t.Errorf("done counts %+v disagree with candidate events %v", e, counts)
					}
					rep.Done(apply.Summary{DryRun: e.DryRun, Removed: e.Removed, WouldRemove: e.WouldRemove,
						Skipped: e.Skipped, Failed: e.Failed, FreedBytes: e.FreedBytes})
				default:
					t.Fatalf("unknown event %q", head.Event)
				}
			}
			if err := sc.Err(); err != nil {
				t.Fatal(err)
			}
			got := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			if len(got) != len(want) {
				t.Fatalf("got %d lines, want %d", len(got), len(want))
			}
			for i := range want {
				if g, w := generic(t, []byte(got[i])), generic(t, []byte(want[i])); !reflect.DeepEqual(g, w) {
					t.Errorf("line %d\n got: %s\nwant: %s", i+1, got[i], want[i])
				}
			}
		})
	}
}

// The CLI itself must tolerate additive changes (unknown fields) in a plan it reads.
func TestContractReadPlanToleratesUnknownFields(t *testing.T) {
	plan, err := readPlan(filepath.Join(fixturesDir, "future", "plan-unknown-fields.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Candidates) == 0 {
		t.Fatal("no candidates decoded")
	}
}
