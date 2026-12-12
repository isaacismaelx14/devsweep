// Package procs lists running processes' working directories using lsof.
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
		return exec.Command("lsof", "-a", "-d", "cwd", "-Fcn", "-w").Output()
	}}
}

// List returns every visible process with its cwd.
func (l Lister) List() ([]cleanup.Process, error) {
	out, err := l.Run()
	// lsof exits non-zero when some processes cannot be inspected; partial output is still valid.
	if err != nil && len(out) == 0 {
		return nil, fmt.Errorf("lsof: %w", err)
	}
	return Parse(out), nil
}

// Parse reads `lsof -F` output: one field per line, prefixed by its identifier.
func Parse(out []byte) []cleanup.Process {
	var procs []cleanup.Process
	var cur cleanup.Process
	valid := false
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
			pid, err := strconv.Atoi(val)
			valid = err == nil
			cur = cleanup.Process{PID: pid}
		case 'c':
			cur.Command = val
		case 'n':
			if valid {
				cur.Cwd = val
				procs = append(procs, cur)
			}
		}
	}
	return procs
}
