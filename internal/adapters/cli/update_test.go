package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/update"
)

type fakeUpdates struct {
	kind      update.InstallKind
	status    update.Status
	checkErr  error
	outcome   update.Outcome
	updateErr error
	notice    string

	checks, updates, notices int
}

func (f *fakeUpdates) Install() update.InstallKind { return f.kind }
func (f *fakeUpdates) Check(context.Context) (update.Status, error) {
	f.checks++
	return f.status, f.checkErr
}
func (f *fakeUpdates) Update(context.Context) (update.Outcome, error) {
	f.updates++
	return f.outcome, f.updateErr
}
func (f *fakeUpdates) Notice(context.Context) string { f.notices++; return f.notice }

type runOpts struct {
	version string
	updates Updates
	tty     bool
	noCheck bool
}

func runWith(t *testing.T, o runOpts, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Run(args, Env{
		Home: "/home/u", Cwd: "/work", NvmDir: "/home/u/.nvm", Now: func() time.Time { return fixedNow },
		Scanner: &fakeScanner{plan: samplePlan()}, Applier: &fakeApplier{},
		Version: o.version, Updates: o.updates, StderrIsTTY: o.tty, NoUpdateCheck: o.noCheck,
		Stdout: &out, Stderr: &errOut,
	})
	return code, out.String(), errOut.String()
}

func TestVersion(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		code, out, _ := runWith(t, runOpts{version: "0.6.0"}, arg)
		if code != ExitOK || out != "devsweep 0.6.0\n" {
			t.Errorf("%s: exit %d out %q", arg, code, out)
		}
	}
	if _, out, _ := runWith(t, runOpts{}, "version"); out != "devsweep dev\n" {
		t.Errorf("default version output = %q", out)
	}
}

func TestUsageMentionsVersionAndUpdate(t *testing.T) {
	_, out, _ := runWith(t, runOpts{}, "help")
	for _, want := range []string{"devsweep version", "devsweep update", "--check"} {
		if !strings.Contains(out, want) {
			t.Errorf("help should mention %q", want)
		}
	}
}

func TestUpdateCheck(t *testing.T) {
	tests := []struct {
		name     string
		u        *fakeUpdates
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{"available", &fakeUpdates{status: update.Status{Current: "0.5.0", Latest: "0.6.0", Available: true}},
			ExitOK, "0.6.0 is available", ""},
		{"up to date", &fakeUpdates{status: update.Status{Current: "0.6.0", Latest: "0.6.0"}},
			ExitOK, "up to date", ""},
		{"release not ready", &fakeUpdates{status: update.Status{Current: "0.5.0", Latest: "0.6.0", Pending: true}},
			ExitOK, "not finished publishing", ""},
		{"dev build", &fakeUpdates{status: update.Status{Current: "dev", Latest: "0.6.0"}},
			ExitOK, "development build", ""},
		{"no release", &fakeUpdates{checkErr: update.ErrNoRelease}, ExitOK, "No release", ""},
		{"network error", &fakeUpdates{checkErr: errors.New("dial tcp: offline")}, ExitFailed, "", "offline"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := runWith(t, runOpts{version: "0.5.0", updates: tt.u}, "update", "--check")
			if code != tt.wantCode || !strings.Contains(out, tt.wantOut) || !strings.Contains(errOut, tt.wantErr) {
				t.Errorf("exit %d out %q err %q", code, out, errOut)
			}
			if tt.u.updates != 0 {
				t.Error("--check must never install")
			}
		})
	}
}

func TestUpdateManagedInstallsPrintTheRightCommand(t *testing.T) {
	tests := []struct {
		kind update.InstallKind
		want string
	}{
		{update.AppBundle, "Devsweep app"},
		{update.LinkedToApp, "Devsweep app"},
		{update.HomebrewFormula, "brew upgrade devsweep"},
		{update.HomebrewCask, "brew upgrade --cask devsweep-app"},
	}
	for _, tt := range tests {
		for _, args := range [][]string{{"update"}, {"update", "--check"}} {
			u := &fakeUpdates{kind: tt.kind}
			code, out, _ := runWith(t, runOpts{version: "0.5.0", updates: u}, args...)
			if code != ExitOK || !strings.Contains(out, tt.want) {
				t.Errorf("%v %v: exit %d out %q, want %q", tt.kind, args, code, out, tt.want)
			}
			if u.checks+u.updates != 0 {
				t.Errorf("%v %v: a managed install must not touch the network", tt.kind, args)
			}
		}
	}
}

func TestUpdateInstall(t *testing.T) {
	tests := []struct {
		name     string
		u        *fakeUpdates
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{"updated", &fakeUpdates{outcome: update.Outcome{Updated: true, From: "0.5.0", To: "0.6.0"}},
			ExitOK, "0.5.0 -> 0.6.0", ""},
		{"up to date", &fakeUpdates{outcome: update.Outcome{UpToDate: true, From: "0.6.0", To: "0.6.0"}},
			ExitOK, "up to date", ""},
		{"no release", &fakeUpdates{updateErr: update.ErrNoRelease}, ExitOK, "No release", ""},
		{"dev build", &fakeUpdates{updateErr: update.ErrDevBuild}, ExitUsage, "", "development build"},
		{"checksum mismatch", &fakeUpdates{updateErr: update.ErrChecksumMismatch}, ExitFailed, "", "checksum mismatch"},
		{"other failure", &fakeUpdates{updateErr: errors.New("permission denied")}, ExitFailed, "", "permission denied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := runWith(t, runOpts{version: "0.5.0", updates: tt.u}, "update")
			if code != tt.wantCode || !strings.Contains(out, tt.wantOut) || !strings.Contains(errOut, tt.wantErr) {
				t.Errorf("exit %d out %q err %q", code, out, errOut)
			}
		})
	}
}

func TestUpdateRejectsExtraArguments(t *testing.T) {
	for _, args := range [][]string{{"update", "now"}, {"update", "--force"}} {
		if code, _, errOut := runWith(t, runOpts{updates: &fakeUpdates{}}, args...); code != ExitUsage || errOut == "" {
			t.Errorf("%v: exit %d err %q", args, code, errOut)
		}
	}
}

func TestUpdateWithoutServiceIsUsageError(t *testing.T) {
	if code, _, _ := runWith(t, runOpts{}, "update"); code != ExitUsage {
		t.Errorf("exit %d", code)
	}
}

func TestPassiveNoticeAfterScan(t *testing.T) {
	u := &fakeUpdates{notice: "devsweep 0.6.0 is available (you have 0.5.0)."}
	code, out, errOut := runWith(t, runOpts{version: "0.5.0", updates: u, tty: true}, "scan")
	if code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errOut, "0.6.0 is available") || strings.Contains(out, "0.6.0 is available") {
		t.Errorf("the notice belongs on stderr only. out %q err %q", out, errOut)
	}
}

func TestPassiveNoticeIsSuppressed(t *testing.T) {
	tests := []struct {
		name string
		o    runOpts
		args []string
	}{
		{"not a terminal", runOpts{tty: false}, []string{"scan"}},
		{"json output", runOpts{tty: true}, []string{"scan", "--json"}},
		{"opted out", runOpts{tty: true, noCheck: true}, []string{"scan"}},
		{"apply", runOpts{tty: true}, []string{"apply", "--plan", "/nonexistent", "aaaa"}},
		{"version", runOpts{tty: true}, []string{"version"}},
		{"help", runOpts{tty: true}, []string{"help"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := &fakeUpdates{notice: "NOTICE"}
			tt.o.updates = u
			_, _, errOut := runWith(t, tt.o, tt.args...)
			if u.notices != 0 || strings.Contains(errOut, "NOTICE") {
				t.Errorf("notice ran %d times; stderr %q", u.notices, errOut)
			}
		})
	}
}

func TestPassiveNoticeWithoutServiceIsFine(t *testing.T) {
	if code, _, _ := runWith(t, runOpts{tty: true}, "scan"); code != ExitOK {
		t.Errorf("exit %d", code)
	}
}
