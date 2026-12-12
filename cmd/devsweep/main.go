// Command devsweep finds developer junk that is safe to reclaim. v0.1 only scans.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/adapters/cli"
	"github.com/isaacismaelx14/devsweep/internal/adapters/fsys"
	"github.com/isaacismaelx14/devsweep/internal/adapters/gitrepo"
	"github.com/isaacismaelx14/devsweep/internal/adapters/procs"
	"github.com/isaacismaelx14/devsweep/internal/scan"
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "devsweep:", err)
		os.Exit(2)
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "devsweep:", err)
		os.Exit(2)
	}
	svc := scan.Service{
		FS:       fsys.OS{},
		Git:      gitrepo.New(),
		Procs:    procs.New(),
		NewSizer: func() scan.Sizer { return fsys.NewSizer() },
	}
	os.Exit(cli.Run(os.Args[1:], cli.Env{
		Home:    home,
		Cwd:     cwd,
		Now:     time.Now,
		Scanner: svc,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}))
}
