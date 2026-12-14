package procs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
)

func TestParseReadsCwdAndExecutable(t *testing.T) {
	out := "p101\ncnode\nfcwd\nn/Users/u/dev/app\nftxt\nn/Users/u/.nvm/versions/node/v25.8.0/bin/node\nftxt\nn/usr/lib/dyld\n" +
		"p202\nczsh\nftxt\nn/bin/zsh\n" + // no cwd visible: still listed with its executable
		"p303\ncls\nfcwd\n"
	got := Parse([]byte(out))
	want := []cleanup.Process{
		{PID: 101, Command: "node", Cwd: "/Users/u/dev/app", Exe: "/Users/u/.nvm/versions/node/v25.8.0/bin/node"},
		{PID: 202, Command: "zsh", Exe: "/bin/zsh"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("process %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParse(t *testing.T) {
	out := "p101\ncnode\nfcwd\nn/Users/u/dev/app\n" +
		"p202\nczsh\nfcwd\nn/Users/u/dev/with space/x\n" +
		"p303\ncls\nfcwd\n" + // no name line: skipped
		"pbad\nn/ignored\n"
	got := Parse([]byte(out))
	want := []cleanup.Process{
		{PID: 101, Command: "node", Cwd: "/Users/u/dev/app"},
		{PID: 202, Command: "zsh", Cwd: "/Users/u/dev/with space/x"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("process %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestListToleratesPartialFailure(t *testing.T) {
	l := Lister{Run: func() ([]byte, error) {
		return []byte("p1\ncsh\nn/tmp\n"), errors.New("exit status 1")
	}}
	got, err := l.List()
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v; want one process and no error", got, err)
	}
}

func TestListFailsWithoutOutput(t *testing.T) {
	l := Lister{Run: func() ([]byte, error) { return nil, errors.New("lsof: not found") }}
	if _, err := l.List(); err == nil {
		t.Fatal("expected error when lsof produced nothing")
	}
}

func TestRealLsofSeesOwnProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("runs lsof")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cwd, _ = filepath.EvalSymlinks(cwd)
	got, err := New().List()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range got {
		if p.PID == os.Getpid() {
			if p.Cwd != cwd {
				t.Fatalf("own cwd = %q, want %q", p.Cwd, cwd)
			}
			exe, _ := os.Executable()
			exe, _ = filepath.EvalSymlinks(exe)
			if p.Exe != exe {
				t.Fatalf("own executable = %q, want %q", p.Exe, exe)
			}
			return
		}
	}
	t.Fatalf("own pid %d not found among %d processes", os.Getpid(), len(got))
}
