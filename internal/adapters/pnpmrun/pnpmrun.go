// Package pnpmrun implements scan.PnpmRunners: it finds pnpm executables that run
// offline (PATH, nvm installs, the corepack cache) and asks each for its store path.
package pnpmrun

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/isaacismaelx14/devsweep/internal/adapters/command"
	"github.com/isaacismaelx14/devsweep/internal/cleanup"
)

// Discoverer implements scan.PnpmRunners.
type Discoverer struct {
	Runner  command.Runner
	BaseEnv []string
}

// New returns a Discoverer using real commands and the current environment.
func New() Discoverer { return Discoverer{Runner: command.Exec{}, BaseEnv: os.Environ()} }

var corepackVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// Discover lists candidate runners and keeps those that report a store path. Commands
// run concurrently; the result is sorted (binaries first, then by path and version).
func (d Discoverer) Discover(home string) ([]cleanup.PnpmRunner, []error) {
	cands := d.candidates(home)
	results := make([]cleanup.PnpmRunner, len(cands))
	errs := make([]error, len(cands))
	var wg sync.WaitGroup
	for i, c := range cands {
		wg.Go(func() { results[i], errs[i] = d.resolve(c, home) })
	}
	wg.Wait()
	var runners []cleanup.PnpmRunner
	var failed []error
	for i := range cands {
		if errs[i] != nil {
			failed = append(failed, errs[i])
			continue
		}
		runners = append(runners, results[i])
	}
	sort.SliceStable(runners, func(i, j int) bool {
		a, b := runners[i], runners[j]
		if a.Corepack != b.Corepack {
			return !a.Corepack
		}
		if a.Exec != b.Exec {
			return a.Exec < b.Exec
		}
		return a.Version < b.Version
	})
	return runners, failed
}

// candidates are runners whose version is known (corepack) or still to be asked.
func (d Discoverer) candidates(home string) []cleanup.PnpmRunner {
	var cands []cleanup.PnpmRunner
	active, _ := d.Runner.LookPath("pnpm")
	if active != "" {
		cands = append(cands, cleanup.PnpmRunner{Exec: active, Active: true})
	}
	nvm, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "pnpm"))
	sort.Strings(nvm)
	for _, p := range nvm {
		if p != active {
			cands = append(cands, cleanup.PnpmRunner{Exec: p})
		}
	}
	if corepack, err := d.Runner.LookPath("corepack"); err == nil {
		entries, _ := os.ReadDir(filepath.Join(d.corepackHome(home), "v1", "pnpm"))
		for _, e := range entries {
			if e.IsDir() && corepackVersion.MatchString(e.Name()) {
				cands = append(cands, cleanup.PnpmRunner{Exec: corepack, Version: e.Name(), Corepack: true})
			}
		}
	}
	return cands
}

func (d Discoverer) corepackHome(home string) string {
	for _, kv := range d.BaseEnv {
		if v, ok := strings.CutPrefix(kv, "COREPACK_HOME="); ok && v != "" {
			return v
		}
	}
	return filepath.Join(home, ".cache", "node", "corepack")
}

func (d Discoverer) resolve(r cleanup.PnpmRunner, home string) (cleanup.PnpmRunner, error) {
	if !r.Corepack {
		out, err := d.run(r, home, "--version")
		if err != nil {
			return r, err
		}
		r.Version = lastLine(out)
	}
	sp, err := d.StorePath(r, home)
	if err != nil {
		return r, err
	}
	r.StorePath = sp
	return r, nil
}

// StorePath runs `store path` from home, so no project's packageManager or .npmrc
// applies, and returns the cleaned absolute path pnpm printed.
func (d Discoverer) StorePath(r cleanup.PnpmRunner, home string) (string, error) {
	out, err := d.run(r, home, "store", "path")
	if err != nil {
		return "", err
	}
	p := lastLine(out)
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%s store path: unexpected output %q", r, p)
	}
	return filepath.Clean(p), nil
}

func (d Discoverer) run(r cleanup.PnpmRunner, home string, args ...string) (string, error) {
	argv := r.Argv(args...)
	env := append(append([]string{}, d.BaseEnv...), r.Env()...)
	stdout, stderr, err := d.Runner.Run(command.Command{Name: argv[0], Args: argv[1:], Env: env, Dir: home})
	if err != nil {
		msg := lastLine(stderr)
		if msg == "" {
			msg = lastLine(stdout)
		}
		return "", fmt.Errorf("%s: %v: %s", strings.Join(argv, " "), err, msg)
	}
	return stdout, nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
