// Package reclaim implements apply.Executor: the only code in devsweep that removes
// anything. Every external command goes through the Runner port.
package reclaim

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/isaacismaelx14/devsweep/internal/adapters/command"
	"github.com/isaacismaelx14/devsweep/internal/apply"
	"github.com/isaacismaelx14/devsweep/internal/cleanup"
)

// Command, Runner and ExecRunner are the shared command port.
type (
	Command    = command.Command
	Runner     = command.Runner
	ExecRunner = command.Exec
)

// Executor implements apply.Executor.
type Executor struct {
	Runner  Runner
	BaseEnv []string
}

// New returns an Executor using real commands and the current environment.
func New() Executor { return Executor{Runner: ExecRunner{}, BaseEnv: os.Environ()} }

// uvLockTimeoutSeconds bounds how long `uv cache prune` waits for a running uv process.
const uvLockTimeoutSeconds = "5"

var uvLocked = regexp.MustCompile(`(?i)\block\b|timed out|timeout`)

// RemoveWorktree runs `git worktree remove` without --force: git itself refuses dirty
// or locked worktrees, and branches are never touched.
func (e Executor) RemoveWorktree(mainRepo, path string) error {
	_, err := e.run("git", []string{"-C", mainRepo, "worktree", "remove", path}, e.env(false))
	return err
}

// RemoveNodeModules removes the tree. os.RemoveAll never follows symlinks inside it.
func (e Executor) RemoveNodeModules(path string) error {
	if err := requireRealDir(path); err != nil {
		return err
	}
	return os.RemoveAll(path)
}

// CleanCache uses each tool's own cleanup where one exists.
func (e Executor) CleanCache(c cleanup.CacheSpec) error {
	switch c.Tool {
	case "npm":
		_, err := e.run("npm", []string{"cache", "clean", "--force"}, e.env(true))
		return err
	case "uv":
		out, err := e.run("uv", []string{"cache", "prune"}, append(e.env(true), "UV_LOCK_TIMEOUT="+uvLockTimeoutSeconds))
		if err != nil && !errors.Is(err, apply.ErrToolMissing) && uvLocked.MatchString(out) {
			return fmt.Errorf("%w: %s", apply.ErrLocked, strings.TrimSpace(out))
		}
		return err
	case "homebrew":
		// Without this, brew may autoremove formulae it considers unused.
		_, err := e.run("brew", []string{"cleanup", "-s", "--prune=all"}, append(e.env(true), "HOMEBREW_NO_AUTOREMOVE=1"))
		return err
	case "bun", "xcode":
		return removeContents(c.Path)
	}
	return fmt.Errorf("no cleanup action for cache tool %q", c.Tool)
}

// PrunePnpmStore runs `store prune` with the pnpm that owns the store, from home so no
// project's packageManager or .npmrc applies. It returns pnpm's output, one line per
// "; "-separated part.
func (e Executor) PrunePnpmStore(r cleanup.PnpmRunner, home string) (string, error) {
	argv := r.Argv("store", "prune")
	out, err := e.runIn(home, argv[0], argv[1:], append(e.env(true), r.Env()...))
	if err != nil {
		return "", err
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "; "), nil
}

// nvmUninstall sources nvm (a shell function, not a binary) and passes the version
// as a positional argument, never interpolated into the script.
const nvmUninstall = `. "$NVM_DIR/nvm.sh" && nvm uninstall "$1"`

// UninstallNode removes one nvm-installed Node version with nvm itself.
func (e Executor) UninstallNode(nvmDir, version string) error {
	if !cleanup.IsNvmVersionDir(version) {
		return fmt.Errorf("refusing to uninstall %q: not an exact nvm version", version)
	}
	if fi, err := os.Lstat(filepath.Join(nvmDir, "nvm.sh")); err != nil || !fi.Mode().IsRegular() {
		return apply.ErrNvmMissing
	}
	env := make([]string, 0, len(e.BaseEnv)+1)
	for _, kv := range e.BaseEnv {
		if !strings.HasPrefix(kv, "NVM_DIR=") {
			env = append(env, kv)
		}
	}
	_, err := e.run("bash", []string{"-c", nvmUninstall, "_", version}, append(env, "NVM_DIR="+nvmDir))
	return err
}

// run returns combined stdout+stderr so callers can inspect tool messages.
func (e Executor) run(name string, args, env []string) (string, error) {
	return e.runIn("", name, args, env)
}

func (e Executor) runIn(dir, name string, args, env []string) (string, error) {
	if _, err := e.Runner.LookPath(name); err != nil {
		return "", fmt.Errorf("%s: %w", name, apply.ErrToolMissing)
	}
	stdout, stderr, err := e.Runner.Run(Command{Name: name, Args: args, Env: env, Dir: dir})
	out := strings.TrimSpace(stdout + "\n" + stderr)
	if err != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = strings.TrimSpace(stdout)
		}
		return out, fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, msg)
	}
	return out, nil
}

// env returns the base environment; GIT_* variables are dropped unless keepGit.
func (e Executor) env(keepGit bool) []string {
	env := make([]string, 0, len(e.BaseEnv))
	for _, kv := range e.BaseEnv {
		if keepGit || !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}

func requireRealDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is not a real directory; refusing", path)
	}
	return nil
}

// removeContents empties dir but keeps it, so the owning tool still finds its cache root.
func removeContents(dir string) error {
	if err := requireRealDir(dir); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
