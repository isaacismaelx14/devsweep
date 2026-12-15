// Command devsweep finds developer junk that is safe to reclaim, and reclaims it on request.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/adapters/cli"
	"github.com/isaacismaelx14/devsweep/internal/adapters/fsys"
	"github.com/isaacismaelx14/devsweep/internal/adapters/gitrepo"
	"github.com/isaacismaelx14/devsweep/internal/adapters/nodeenv"
	"github.com/isaacismaelx14/devsweep/internal/adapters/pnpmrun"
	"github.com/isaacismaelx14/devsweep/internal/adapters/procs"
	"github.com/isaacismaelx14/devsweep/internal/adapters/reclaim"
	"github.com/isaacismaelx14/devsweep/internal/adapters/updates"
	"github.com/isaacismaelx14/devsweep/internal/apply"
	"github.com/isaacismaelx14/devsweep/internal/scan"
	"github.com/isaacismaelx14/devsweep/internal/update"
	"github.com/isaacismaelx14/devsweep/internal/version"
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "devsweep:", err)
		os.Exit(cli.ExitUsage)
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "devsweep:", err)
		os.Exit(cli.ExitUsage)
	}
	nvmDir := os.Getenv("NVM_DIR")
	if nvmDir == "" {
		nvmDir = filepath.Join(home, ".nvm")
	}
	git := gitrepo.New()
	lister := procs.New()
	pnpm := pnpmrun.New()
	scanner := scan.Service{
		FS:       fsys.OS{},
		Git:      git,
		Procs:    lister,
		NewSizer: func() scan.Sizer { return fsys.NewSizer() },
		Pnpm:     pnpm,
		Node:     nodeenv.New(),
	}
	applier := apply.Service{
		Classifier: scanner,
		FS:         fsys.OS{},
		Git:        git,
		Executor:   reclaim.New(),
		Procs:      lister,
		Pnpm:       pnpm,
	}
	os.Exit(cli.Run(os.Args[1:], cli.Env{
		Home:    home,
		Cwd:     cwd,
		NvmDir:  nvmDir,
		Now:     time.Now,
		Scanner: scanner,
		Applier: applier,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,

		Version:       version.Version,
		Updates:       updater(home),
		StderrIsTTY:   isTerminal(os.Stderr),
		NoUpdateCheck: noUpdateCheck(),
	}))
}

// updater wires self-update to the running executable. If the executable's path
// cannot be found, self-update is simply unavailable.
func updater(home string) cli.Updates {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		resolved = exe
	}
	return update.Service{
		Current:  version.Version,
		Exe:      exe,
		Resolved: resolved,
		Arch:     runtime.GOARCH,
		Source:   updates.NewGitHub(version.Version),
		Replacer: updates.Replacer{},
		Cache:    updates.FileCache{Path: updates.CachePath(home)},
		Now:      time.Now,
	}
}

// noUpdateCheck reports the opt-out: any value except empty or "0".
func noUpdateCheck() bool {
	v := os.Getenv("DEVSWEEP_NO_UPDATE_CHECK")
	return v != "" && v != "0"
}
