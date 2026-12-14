// Package procs lists running processes' working directories and executables using lsof.
package procs

import (
	"bufio"
	"bytes"
	"fmt"
	"os/exec"
	"strconv"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
)

// Lister implements scan.ProcessLister.
type Lister struct {
	// Run returns lsof's field output. Injectable for tests.
	Run func() ([]byte, error)
}

// New returns a Lister backed by the real lsof binary.
func New() Lister {
	return Lister{Run: func() ([]byte, error) {
		// One call for both: txt adds ~0.1s over cwd alone on a busy machine.
		return exec.Command("lsof", "-a", "-d", "cwd,txt", "-Fcfn", "-w").Output()
	}}
}

// List returns every visible process with its cwd and executable.
func (l Lister) List() ([]cleanup.Process, error) {
	out, err := l.Run()
	// lsof exits non-zero when some processes cannot be inspected; partial output is still valid.
	if err != nil && len(out) == 0 {
		return nil, fmt.Errorf("lsof: %w", err)
	}
	return Parse(out), nil
}

// Parse reads `lsof -F` output: one field per line, prefixed by its identifier. A
// name after an "fcwd" field (or with no fd field) is the cwd; the first name after
// "ftxt" is the executable. Processes with neither are dropped.
func Parse(out []byte) []cleanup.Process {
	var procs []cleanup.Process
	var cur cleanup.Process
	valid, fd := false, ""
	flush := func() {
		if valid && (cur.Cwd != "" || cur.Exe != "") {
			procs = append(procs, cur)
		}
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		val := line[1:]
		switch line[0] {
		case 'p':
			flush()
			pid, err := strconv.Atoi(val)
			valid, fd = err == nil, ""
			cur = cleanup.Process{PID: pid}
		case 'c':
			cur.Command = val
		case 'f':
			fd = val
		case 'n':
			switch fd {
			case "", "cwd":
				cur.Cwd = val
			case "txt":
				if cur.Exe == "" {
					cur.Exe = val
				}
			}
		}
	}
	flush()
	return procs
}
