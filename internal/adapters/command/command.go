// Package command runs external programs for adapters that need them.
package command

import (
	"bytes"
	"os/exec"
)

// Command is an external program invocation. Dir is the working directory; empty
// means the current one.
type Command struct {
	Name string
	Args []string
	Env  []string
	Dir  string
}

// Runner runs external programs.
type Runner interface {
	LookPath(name string) (string, error)
	Run(c Command) (stdout, stderr string, err error)
}

// Exec is the real Runner.
type Exec struct{}

func (Exec) LookPath(name string) (string, error) { return exec.LookPath(name) }

func (Exec) Run(c Command) (string, string, error) {
	cmd := exec.Command(c.Name, c.Args...)
	cmd.Env, cmd.Dir = c.Env, c.Dir
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	return out.String(), errOut.String(), err
}
