// Package gitrepo reads git metadata from disk and runs a read-only `git status`.
package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
)

// Repo implements scan.Git.
type Repo struct {
	// BaseEnv is the environment for git; GIT_* variables in it are dropped.
	BaseEnv []string
}

// New returns a Repo using the current process environment.
func New() Repo { return Repo{BaseEnv: os.Environ()} }

// ReadLink parses <dir>/.git ("gitdir: <path>"). A relative path is resolved against dir.
func (Repo) ReadLink(dir string) (scan.WorktreeLink, error) {
	gitFile := filepath.Join(dir, ".git")
	raw, err := os.ReadFile(gitFile)
	if err != nil {
		return scan.WorktreeLink{}, err
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	target, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	target = strings.TrimSpace(target)
	if !ok || target == "" {
		return scan.WorktreeLink{}, fmt.Errorf("%s: not a gitdir link", gitFile)
	}
	gitDir := resolve(dir, target)
	link := scan.WorktreeLink{GitFile: gitFile, GitDir: gitDir}
	if fi, err := os.Stat(gitDir); err == nil && fi.IsDir() {
		link.GitDirExists = true
		_, err := os.Lstat(filepath.Join(gitDir, "commondir"))
		link.Linked = err == nil
	}
	return link, nil
}

// ReadMetadata reads a metadata dir. Activity comes from logs/HEAD (fallback HEAD):
// the index is deliberately ignored because `git status` rewrites it.
func (Repo) ReadMetadata(gitDir string) (scan.Metadata, error) {
	md := scan.Metadata{GitDir: gitDir}
	if _, err := os.Stat(gitDir); err != nil {
		return md, err
	}
	if c, err := readTrimmed(filepath.Join(gitDir, "commondir")); err == nil {
		md.CommonDir = resolve(gitDir, c)
	}
	if b, err := readTrimmed(filepath.Join(gitDir, "gitdir")); err == nil {
		md.BackLink = resolve(gitDir, b)
	}
	if reason, err := readTrimmed(filepath.Join(gitDir, "locked")); err == nil {
		md.Locked, md.LockReason = true, reason
	} else if !errors.Is(err, fs.ErrNotExist) {
		md.Locked = true // unreadable lock file: assume locked
	}
	for _, src := range []string{"logs/HEAD", "HEAD"} {
		if fi, err := os.Lstat(filepath.Join(gitDir, src)); err == nil {
			md.Activity = cleanup.Activity{At: fi.ModTime(), Source: src}
			break
		}
	}
	return md, nil
}

// Registrations lists <commonDir>/worktrees/*/gitdir.
func (Repo) Registrations(commonDir string) ([]scan.Registration, error) {
	entries, err := os.ReadDir(filepath.Join(commonDir, "worktrees"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var regs []scan.Registration
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		meta := filepath.Join(commonDir, "worktrees", e.Name())
		gitFile, err := readTrimmed(filepath.Join(meta, "gitdir"))
		if err != nil {
			continue
		}
		regs = append(regs, scan.Registration{MetaDir: meta, GitFile: resolve(meta, gitFile)})
	}
	return regs, nil
}

// Status runs `git status` against an explicit GIT_DIR/GIT_WORK_TREE pair, so the
// metadata dir is never guessed. Optional locks are disabled so git does not
// refresh and rewrite the index.
func (r Repo) Status(workTree, gitDir string) (scan.GitStatus, error) {
	cmd := exec.Command("git",
		"--no-optional-locks", "-c", "core.fsmonitor=false",
		"status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	cmd.Dir = workTree
	cmd.Env = append(r.env(), "GIT_DIR="+gitDir, "GIT_WORK_TREE="+workTree, "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return scan.GitStatus{}, fmt.Errorf("git status: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var st scan.GitStatus
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		rec := fields[i]
		if len(rec) < 4 {
			continue
		}
		st.Dirty++
		if rec[0] == 'R' || rec[0] == 'C' {
			i++ // the next field is the original path
		}
		path := strings.TrimSuffix(rec[3:], "/")
		if fi, err := os.Lstat(filepath.Join(workTree, path)); err == nil && fi.ModTime().After(st.NewestChange) {
			st.NewestChange = fi.ModTime()
		}
	}
	return st, nil
}

func (r Repo) env() []string {
	env := make([]string, 0, len(r.BaseEnv))
	for _, kv := range r.BaseEnv {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}

func readTrimmed(path string) (string, error) {
	b, err := os.ReadFile(path)
	return strings.TrimSpace(string(b)), err
}

func resolve(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

var _ = time.Time{}
