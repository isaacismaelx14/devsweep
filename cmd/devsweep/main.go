// Command devsweep finds developer junk that is safe to reclaim, and reclaims it on request.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/adapters/cli"
	"github.com/isaacismaelx14/devsweep/internal/adapters/fsys"
	"github.com/isaacismaelx14/devsweep/internal/adapters/gitrepo"
	"github.com/isaacismaelx14/devsweep/internal/adapters/nodeenv"
	"github.com/isaacismaelx14/devsweep/internal/adapters/pnpmrun"
	"github.com/isaacismaelx14/devsweep/internal/adapters/procs"
	"github.com/isaacismaelx14/devsweep/internal/adapters/reclaim"
	"github.com/isaacismaelx14/devsweep/internal/apply"
	"github.com/isaacismaelx14/devsweep/internal/scan"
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
	}))
}
