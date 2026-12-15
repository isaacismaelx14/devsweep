package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/isaacismaelx14/devsweep/internal/update"
)

// Updates is the self-update use case. update.Service satisfies it.
type Updates interface {
	Install() update.InstallKind
	Check(ctx context.Context) (update.Status, error)
	Update(ctx context.Context) (update.Outcome, error)
	// Notice returns a one-line "new version" message, or "".
	Notice(ctx context.Context) string
}

func versionString(env Env) string {
	if env.Version == "" {
		return "dev"
	}
	return env.Version
}

func runVersion(env Env) int {
	fmt.Fprintf(env.Stdout, "devsweep %s\n", versionString(env))
	return ExitOK
}

func runUpdate(args []string, env Env) int {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	check := fs.Bool("check", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(env.Stdout, usage)
			return ExitOK
		}
		return usageError(env, err.Error())
	}
	if fs.NArg() > 0 {
		return usageError(env, fmt.Sprintf("unexpected argument %q", fs.Arg(0)))
	}
	if env.Updates == nil {
		return usageError(env, "self-update is not available in this build")
	}

	// Installs that someone else updates never touch the network.
	if kind := env.Updates.Install(); kind != update.Standalone {
		printManaged(env, kind)
		return ExitOK
	}

	ctx := context.Background()
	if *check {
		st, err := env.Updates.Check(ctx)
		switch {
		case errors.Is(err, update.ErrNoRelease):
			fmt.Fprintln(env.Stdout, "No release found yet.")
			return ExitOK
		case err != nil:
			fmt.Fprintf(env.Stderr, "devsweep: could not check for updates: %v\n", err)
			return ExitFailed
		case st.Current == "dev" || st.Current == "":
			fmt.Fprintf(env.Stdout, "This is a development build. The latest release is %s.\n", st.Latest)
		case st.Pending:
			fmt.Fprintf(env.Stdout, "devsweep %s was released but is not finished publishing. Try again in a few minutes.\n", st.Latest)
		case st.Available:
			fmt.Fprintf(env.Stdout, "devsweep %s is available (you have %s). Run: devsweep update\n", st.Latest, st.Current)
		default:
			fmt.Fprintf(env.Stdout, "devsweep %s is up to date.\n", st.Current)
		}
		return ExitOK
	}

	out, err := env.Updates.Update(ctx)
	switch {
	case errors.Is(err, update.ErrNoRelease):
		fmt.Fprintln(env.Stdout, "No release found yet.")
		return ExitOK
	case errors.Is(err, update.ErrDevBuild):
		fmt.Fprintf(env.Stderr, "devsweep: %v; install a release to use `devsweep update`\n", err)
		return ExitUsage
	case err != nil:
		fmt.Fprintf(env.Stderr, "devsweep: update failed, the installed version was not changed: %v\n", err)
		return ExitFailed
	case out.Updated:
		fmt.Fprintf(env.Stdout, "Updated devsweep %s -> %s.\n", out.From, out.To)
	case out.UpToDate:
		fmt.Fprintf(env.Stdout, "devsweep %s is up to date.\n", out.From)
	}
	return ExitOK
}

func printManaged(env Env, kind update.InstallKind) {
	if cmd := kind.Command(); cmd != "" {
		fmt.Fprintf(env.Stdout, "devsweep was installed with Homebrew. Update it with: %s\n", cmd)
		return
	}
	fmt.Fprintln(env.Stdout, "This devsweep is part of the Devsweep app, which updates it. Use Check for Updates… in the app.")
}

// passiveNotice prints the "new version available" line to stderr when it is
// allowed: an interactive terminal, not --json, and not opted out.
func passiveNotice(env Env) {
	if env.Updates == nil || !env.StderrIsTTY || env.NoUpdateCheck {
		return
	}
	if msg := env.Updates.Notice(context.Background()); msg != "" {
		fmt.Fprintf(env.Stderr, "\n%s\n", msg)
	}
}
