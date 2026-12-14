package pnpmrun

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/isaacismaelx14/devsweep/internal/adapters/command"
	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
)

var _ scan.PnpmRunners = Discoverer{}

// fakeRunner answers by argv ("prog arg arg"); unknown commands fail.
type fakeRunner struct {
	paths map[string]string
	out   map[string]string
	mu    sync.Mutex
	calls []command.Command
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if p, ok := f.paths[name]; ok {
		return p, nil
	}
	return "", exec.ErrNotFound
}

func (f *fakeRunner) Run(c command.Command) (string, string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	key := strings.Join(append([]string{c.Name}, c.Args...), " ")
	if out, ok := f.out[key]; ok {
		return out, "", nil
	}
	return "", "ERR_PNPM_BROKEN something failed", errors.New("exit status 1")
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o755); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (home string, r *fakeRunner) {
	home = t.TempDir()
	v20 := filepath.Join(home, ".nvm/versions/node/v20.0.0/bin/pnpm")
	v22 := filepath.Join(home, ".nvm/versions/node/v22.0.0/bin/pnpm")
	touch(t, v20)
	touch(t, v22)
	cp := filepath.Join(home, ".cache/node/corepack/v1/pnpm")
	for _, d := range []string{"9.15.0", "10.6.2"} {
		if err := os.MkdirAll(filepath.Join(cp, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	touch(t, filepath.Join(cp, "README.md"))
	store := filepath.Join(home, "Library/pnpm/store")
	r = &fakeRunner{
		paths: map[string]string{"pnpm": v22, "corepack": "/usr/local/bin/corepack"},
		out: map[string]string{
			// The 10.x binary deliberately reports v3: only the output decides the mapping.
			v20 + " --version":  "10.1.0\n",
			v20 + " store path": "\n" + store + "/v3\n",
			v22 + " --version":  "11.7.0\n",
			v22 + " store path": store + "/v11\n",
			"/usr/local/bin/corepack pnpm@9.15.0 store path": store + "/v3\n",
			// corepack pnpm@10.6.2 store path fails (not cached).
		},
	}
	return home, r
}

func TestDiscoverUsesStorePathOutput(t *testing.T) {
	home, r := fixture(t)
	runners, errs := Discoverer{Runner: r, BaseEnv: []string{"PATH=/bin"}}.Discover(home)
	store := filepath.Join(home, "Library/pnpm/store")
	want := []cleanup.PnpmRunner{
		{Exec: filepath.Join(home, ".nvm/versions/node/v20.0.0/bin/pnpm"), Version: "10.1.0", StorePath: store + "/v3"},
		{Exec: filepath.Join(home, ".nvm/versions/node/v22.0.0/bin/pnpm"), Version: "11.7.0", Active: true, StorePath: store + "/v11"},
		{Exec: "/usr/local/bin/corepack", Version: "9.15.0", Corepack: true, StorePath: store + "/v3"},
	}
	if !reflect.DeepEqual(runners, want) {
		t.Fatalf("runners:\n got %+v\nwant %+v", runners, want)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "pnpm@10.6.2") || !strings.Contains(errs[0].Error(), "ERR_PNPM_BROKEN") {
		t.Fatalf("errs = %v", errs)
	}
	for _, c := range r.calls {
		if c.Dir != home {
			t.Errorf("%s %v ran in %q, want home", c.Name, c.Args, c.Dir)
		}
		if !slices.Contains(c.Env, "PATH=/bin") || !slices.Contains(c.Env, "npm_config_manage_package_manager_versions=false") {
			t.Errorf("env %q", c.Env)
		}
		corepack := c.Name == "/usr/local/bin/corepack"
		if slices.Contains(c.Env, "COREPACK_ENABLE_NETWORK=0") != corepack || slices.Contains(c.Env, "COREPACK_ENABLE_DOWNLOAD_PROMPT=0") != corepack {
			t.Errorf("%s: offline env must be set exactly for corepack: %q", c.Name, c.Env)
		}
	}
}

func TestDiscoverWithoutPnpmOrCorepack(t *testing.T) {
	runners, errs := Discoverer{Runner: &fakeRunner{}}.Discover(t.TempDir())
	if len(runners) != 0 || len(errs) != 0 {
		t.Fatalf("runners %v errs %v", runners, errs)
	}
}

func TestStorePathRejectsNonAbsoluteOutput(t *testing.T) {
	r := &fakeRunner{paths: map[string]string{}, out: map[string]string{"/p store path": "WARN something\n"}}
	if _, err := (Discoverer{Runner: r}).StorePath(cleanup.PnpmRunner{Exec: "/p"}, "/h"); err == nil {
		t.Fatal("expected an error for output that is not an absolute path")
	}
	r.out["/p store path"] = "/h/Library/pnpm/store/v10/\n"
	got, err := (Discoverer{Runner: r}).StorePath(cleanup.PnpmRunner{Exec: "/p"}, "/h")
	if err != nil || got != "/h/Library/pnpm/store/v10" {
		t.Fatalf("got %q, %v", got, err)
	}
}
