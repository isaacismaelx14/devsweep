// Package nodeenv implements scan.NodeLocator: it finds the node the user's shell runs.
package nodeenv

import (
	"errors"
	"os/exec"
	"path/filepath"
)

// Locator implements scan.NodeLocator.
type Locator struct {
	LookPath func(name string) (string, error)
}

// New returns a Locator that searches the current PATH.
func New() Locator { return Locator{LookPath: exec.LookPath} }

// ActiveNode returns the symlink-resolved path of the node on PATH, or "" if none.
func (l Locator) ActiveNode() (string, error) {
	p, err := l.LookPath("node")
	if errors.Is(err, exec.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}
