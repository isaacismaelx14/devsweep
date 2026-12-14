package reclaim

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isaacismaelx14/devsweep/internal/apply"
	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/testgit"
)

var _ apply.Executor = Executor{}

type fakeRunner struct {
	missing map[string]bool
	stdout  string
	stderr  string
	err     error
	calls   []Command
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if f.missing[name] {
		return "", exec.ErrNotFound
	}
	return "/bin/" + name, nil
}

func (f *fakeRunner) Run(c Command) (string, string, error) {
	f.calls = append(f.calls, c)
	return f.stdout, f.stderr, f.err
}

func baseEnv() []string { return []string{"PATH=/bin", "GIT_DIR=/evil", "HOME=/h"} }

func TestCacheCommands(t *testing.T) {
	tests := []struct {
		tool    string
		argv    []string
		wantEnv []string
	}{
		{"npm", []string{"npm", "cache", "clean", "--force"}, nil},
		{"uv", []string{"uv", "cache", "prune"}, []string{"UV_LOCK_TIMEOUT=5"}},
		{"homebrew", []string{"brew", "cleanup", "-s", "--prune=all"}, []string{"HOMEBREW_NO_AUTOREMOVE=1"}},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			r := &fakeRunner{}
			if err := (Executor{Runner: r, BaseEnv: baseEnv()}).CleanCache(cleanup.CacheSpec{Tool: tt.tool, Path: "/h/cache"}); err != nil {
				t.Fatal(err)
			}
			if len(r.calls) != 1 {
				t.Fatalf("calls = %+v", r.calls)
			}
			c := r.calls[0]
			if got := append([]string{c.Name}, c.Args...); !slices.Equal(got, tt.argv) {
				t.Errorf("argv = %q, want %q", got, tt.argv)
			}
			if slices.Contains(c.Args, "--force") && tt.tool != "npm" {
				t.Errorf("%s must not be forced", tt.tool)
			}
			for _, kv := range append([]string{"PATH=/bin", "HOME=/h"}, tt.wantEnv...) {
				if !slices.Contains(c.Env, kv) {
					t.Errorf("env %q lacks %q", c.Env, kv)
				}
			}
		})
	}
}

func TestMissingToolIsReportedNotRun(t *testing.T) {
	for _, tool := range []string{"npm", "uv", "homebrew"} {
		r := &fakeRunner{missing: map[string]bool{"npm": true, "uv": true, "brew": true}}
		err := Executor{Runner: r}.CleanCache(cleanup.CacheSpec{Tool: tool})
		if !errors.Is(err, apply.ErrToolMissing) || len(r.calls) != 0 {
			t.Errorf("%s: err = %v, calls = %v", tool, err, r.calls)
		}
	}
	r := &fakeRunner{missing: map[string]bool{"git": true}}
	if err := (Executor{Runner: r}).RemoveWorktree("/m", "/w"); !errors.Is(err, apply.ErrToolMissing) {
		t.Errorf("git missing: %v", err)
	}
}

func TestUVLockIsDistinguishedFromFailure(t *testing.T) {
	tests := []struct {
		stderr string
		locked bool
	}{
		{"error: Timed out waiting for lock on `/h/.cache/uv/.lock`", true},
		{"Waiting for another uv process to release the lock", true},
		{"error: failed to remove file: Permission denied", false},
	}
	for _, tt := range tests {
		r := &fakeRunner{stderr: tt.stderr, err: errors.New("exit status 2")}
		err := Executor{Runner: r}.CleanCache(cleanup.CacheSpec{Tool: "uv"})
		if errors.Is(err, apply.ErrLocked) != tt.locked || err == nil {
			t.Errorf("%q: err = %v, locked want %v", tt.stderr, err, tt.locked)
		}
		if !tt.locked && !strings.Contains(err.Error(), "Permission denied") {
			t.Errorf("failure must carry the tool's message: %v", err)
		}
	}
}

func TestRemoveWorktreeArgvAndEnv(t *testing.T) {
	r := &fakeRunner{}
	if err := (Executor{Runner: r, BaseEnv: baseEnv()}).RemoveWorktree("/dev/app", "/dev/app-wt"); err != nil {
		t.Fatal(err)
	}
	c := r.calls[0]
	want := []string{"git", "-C", "/dev/app", "worktree", "remove", "/dev/app-wt"}
	if got := append([]string{c.Name}, c.Args...); !slices.Equal(got, want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
	if slices.Contains(c.Env, "GIT_DIR=/evil") || !slices.Contains(c.Env, "PATH=/bin") {
		t.Errorf("env = %q: GIT_* must be dropped, the rest kept", c.Env)
	}
}

func TestRemoveWorktreeFailureCarriesGitMessage(t *testing.T) {
	r := &fakeRunner{stderr: "fatal: '/w' contains modified or untracked files, use --force to delete it\n", err: errors.New("exit status 128")}
	err := Executor{Runner: r}.RemoveWorktree("/m", "/w")
	if err == nil || !strings.Contains(err.Error(), "contains modified or untracked files") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnknownCacheToolFails(t *testing.T) {
	if err := (Executor{Runner: &fakeRunner{}}).CleanCache(cleanup.CacheSpec{Tool: "docker"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestRemoveContentsKeepsDirAndDoesNotFollowSymlinks(t *testing.T) {
	for _, tool := range []string{"bun", "xcode"} {
		t.Run(tool, func(t *testing.T) {
			outside := testgit.TempDir(t)
			testgit.WriteFile(t, filepath.Join(outside, "precious"), "keep me")
			cache := filepath.Join(testgit.TempDir(t), "cache")
			testgit.WriteFile(t, filepath.Join(cache, "a", "b", "c.bin"), "x")
			testgit.WriteFile(t, filepath.Join(cache, "top.bin"), "x")
			if err := os.Symlink(outside, filepath.Join(cache, "link")); err != nil {
				t.Fatal(err)
			}
			r := &fakeRunner{}
			if err := (Executor{Runner: r}).CleanCache(cleanup.CacheSpec{Tool: tool, Path: cache}); err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(cache)
			if err != nil || len(entries) != 0 {
				t.Fatalf("cache dir must remain and be empty: %v %v", entries, err)
			}
			if _, err := os.Stat(filepath.Join(outside, "precious")); err != nil {
				t.Fatalf("symlink target was touched: %v", err)
			}
			if len(r.calls) != 0 {
				t.Errorf("no command expected, got %v", r.calls)
			}
		})
	}
}

func TestRemoveContentsRefusesSymlinkedCacheDir(t *testing.T) {
	outside := testgit.TempDir(t)
	testgit.WriteFile(t, filepath.Join(outside, "precious"), "keep me")
	link := filepath.Join(testgit.TempDir(t), "DerivedData")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err := (Executor{}).CleanCache(cleanup.CacheSpec{Tool: "xcode", Path: link}); err == nil {
		t.Fatal("expected refusal")
	}
	if _, err := os.Stat(filepath.Join(outside, "precious")); err != nil {
		t.Fatal("target was touched")
	}
}

func TestRemoveNodeModules(t *testing.T) {
	outside := testgit.TempDir(t)
	testgit.WriteFile(t, filepath.Join(outside, "precious"), "keep me")
	nm := filepath.Join(testgit.TempDir(t), "node_modules")
	testgit.WriteFile(t, filepath.Join(nm, "pkg", "index.js"), "x")
	if err := os.Symlink(outside, filepath.Join(nm, ".bin-link")); err != nil {
		t.Fatal(err)
	}
	if err := (Executor{}).RemoveNodeModules(nm); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(nm); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("node_modules still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "precious")); err != nil {
		t.Fatal("symlink target inside node_modules was followed")
	}
}

func TestRemoveNodeModulesRefusesSymlink(t *testing.T) {
	outside := testgit.TempDir(t)
	testgit.WriteFile(t, filepath.Join(outside, "precious"), "keep me")
	nm := filepath.Join(testgit.TempDir(t), "node_modules")
	if err := os.Symlink(outside, nm); err != nil {
		t.Fatal(err)
	}
	if err := (Executor{}).RemoveNodeModules(nm); err == nil {
		t.Fatal("expected refusal")
	}
	if _, err := os.Lstat(nm); err != nil {
		t.Fatal("the symlink itself must be left alone")
	}
	if _, err := os.Stat(filepath.Join(outside, "precious")); err != nil {
		t.Fatal("target was touched")
	}
}

func realExecutor() Executor { return Executor{Runner: ExecRunner{}, BaseEnv: testgit.Env()} }

func TestRealWorktreeRemoveKeepsBranch(t *testing.T) {
	root := testgit.TempDir(t)
	main, wt := filepath.Join(root, "app"), filepath.Join(root, "app-wt")
	testgit.InitRepo(t, main)
	testgit.AddWorktree(t, main, wt, "feature/keep-me")
	testgit.WriteFile(t, filepath.Join(wt, "work.txt"), "committed work\n")
	testgit.Run(t, wt, "add", "work.txt")
	testgit.Run(t, wt, "commit", "-q", "-m", "work")

	if err := realExecutor().RemoveWorktree(main, wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(wt); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("worktree dir still exists: %v", err)
	}
	if out := testgit.Run(t, main, "branch", "--list", "feature/keep-me"); !strings.Contains(out, "feature/keep-me") {
		t.Fatalf("branch was deleted: %q", out)
	}
	if out := testgit.Run(t, main, "log", "-1", "--format=%s", "feature/keep-me"); out != "work" {
		t.Fatalf("branch lost its commit: %q", out)
	}
	if out := testgit.Run(t, main, "worktree", "list"); strings.Contains(out, "app-wt") {
		t.Fatalf("worktree still registered: %s", out)
	}
}

func TestRealWorktreeRemoveRefusesDirtyWorktree(t *testing.T) {
	root := testgit.TempDir(t)
	main, wt := filepath.Join(root, "app"), filepath.Join(root, "app-wt")
	testgit.InitRepo(t, main)
	testgit.AddWorktree(t, main, wt, "wip")
	testgit.WriteFile(t, filepath.Join(wt, "README"), "uncommitted\n")

	err := realExecutor().RemoveWorktree(main, wt)
	if err == nil || !strings.Contains(err.Error(), "modified or untracked") {
		t.Fatalf("err = %v, want git's refusal", err)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, "README")); string(b) != "uncommitted\n" {
		t.Fatal("dirty worktree was touched")
	}
}

func TestPrunePnpmStoreRunsTheOwningRunnerFromHome(t *testing.T) {
	tests := []struct {
		name    string
		runner  cleanup.PnpmRunner
		argv    []string
		wantEnv []string
	}{
		{"binary", cleanup.PnpmRunner{Exec: "/n/v22/bin/pnpm", Version: "10.33.0"},
			[]string{"/n/v22/bin/pnpm", "store", "prune"}, []string{"npm_config_manage_package_manager_versions=false"}},
		{"corepack", cleanup.PnpmRunner{Exec: "/usr/local/bin/corepack", Version: "9.15.0", Corepack: true},
			[]string{"/usr/local/bin/corepack", "pnpm@9.15.0", "store", "prune"},
			[]string{"COREPACK_ENABLE_NETWORK=0", "COREPACK_ENABLE_DOWNLOAD_PROMPT=0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &fakeRunner{stdout: "Removed all cached metadata files\nRemoved 4528 files\nRemoved 123 packages\n"}
			summary, err := (Executor{Runner: r, BaseEnv: baseEnv()}).PrunePnpmStore(tt.runner, "/h")
			if err != nil {
				t.Fatal(err)
			}
			if summary != "Removed all cached metadata files; Removed 4528 files; Removed 123 packages" {
				t.Errorf("summary = %q", summary)
			}
			c := r.calls[0]
			if got := append([]string{c.Name}, c.Args...); len(r.calls) != 1 || !slices.Equal(got, tt.argv) {
				t.Fatalf("argv = %q, want %q", got, tt.argv)
			}
			if c.Dir != "/h" {
				t.Errorf("cwd = %q, want home", c.Dir)
			}
			for _, kv := range append([]string{"PATH=/bin", "HOME=/h"}, tt.wantEnv...) {
				if !slices.Contains(c.Env, kv) {
					t.Errorf("env %q lacks %q", c.Env, kv)
				}
			}
		})
	}
}

func TestPrunePnpmStoreFailures(t *testing.T) {
	cp := cleanup.PnpmRunner{Exec: "/usr/local/bin/corepack", Version: "9.15.0", Corepack: true}
	missing := &fakeRunner{missing: map[string]bool{"/usr/local/bin/corepack": true}}
	if _, err := (Executor{Runner: missing}).PrunePnpmStore(cp, "/h"); !errors.Is(err, apply.ErrToolMissing) {
		t.Fatalf("missing runner: %v", err)
	}
	failing := &fakeRunner{err: errors.New("exit status 1"), stderr: "Usage Error: Network access disabled"}
	_, err := (Executor{Runner: failing}).PrunePnpmStore(cp, "/h")
	if err == nil || !strings.Contains(err.Error(), "Network access disabled") {
		t.Fatalf("failure must carry pnpm's message: %v", err)
	}
}

func TestUninstallNodeRunsNvmUninstall(t *testing.T) {
	nvm := t.TempDir()
	testgit.WriteFile(t, filepath.Join(nvm, "nvm.sh"), "# nvm")
	r := &fakeRunner{}
	base := append(baseEnv(), "NVM_DIR=/somewhere/else")
	if err := (Executor{Runner: r, BaseEnv: base}).UninstallNode(nvm, "v20.19.4"); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("calls = %+v", r.calls)
	}
	c := r.calls[0]
	want := []string{"bash", "-c", `. "$NVM_DIR/nvm.sh" && nvm uninstall "$1"`, "_", "v20.19.4"}
	if got := append([]string{c.Name}, c.Args...); !slices.Equal(got, want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
	if !slices.Contains(c.Env, "NVM_DIR="+nvm) || slices.Contains(c.Env, "NVM_DIR=/somewhere/else") || !slices.Contains(c.Env, "PATH=/bin") {
		t.Fatalf("env = %q", c.Env)
	}
}

func TestUninstallNodeWithoutNvm(t *testing.T) {
	r := &fakeRunner{}
	err := (Executor{Runner: r}).UninstallNode(t.TempDir(), "v20.19.4")
	if !errors.Is(err, apply.ErrNvmMissing) || len(r.calls) != 0 {
		t.Fatalf("err = %v, calls %v", err, r.calls)
	}
}

func TestUninstallNodeRefusesBadVersions(t *testing.T) {
	nvm := t.TempDir()
	testgit.WriteFile(t, filepath.Join(nvm, "nvm.sh"), "# nvm")
	for _, v := range []string{"node", "--lts", "v20", "../v20.19.4", "v20.19.4; rm -rf /"} {
		r := &fakeRunner{}
		if err := (Executor{Runner: r}).UninstallNode(nvm, v); err == nil || len(r.calls) != 0 {
			t.Errorf("%q: err = %v, calls %v", v, err, r.calls)
		}
	}
}
