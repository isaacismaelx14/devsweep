package update

import "strings"

// InstallKind is how the running executable got onto the machine, which decides
// who is responsible for updating it.
type InstallKind int

const (
	// Standalone is a plain binary (install.sh, a release tarball, go build).
	// devsweep updates it itself.
	Standalone InstallKind = iota
	// AppBundle is the CLI inside Devsweep.app/Contents/Helpers.
	AppBundle
	// LinkedToApp is a symlink to the bundled CLI that is not in a Homebrew bin
	// directory, such as the one install.sh --app creates.
	LinkedToApp
	// HomebrewFormula is the formula's binary (resolves into a Cellar).
	HomebrewFormula
	// HomebrewCask is the cask's linked binary: a Homebrew bin symlink that
	// resolves into the app bundle.
	HomebrewCask
)

func (k InstallKind) String() string {
	switch k {
	case AppBundle:
		return "app bundle"
	case LinkedToApp:
		return "linked to the app"
	case HomebrewFormula:
		return "Homebrew formula"
	case HomebrewCask:
		return "Homebrew cask"
	}
	return "standalone"
}

// Command is what the user runs to update this kind of install, or "" when the
// Devsweep app does it.
func (k InstallKind) Command() string {
	switch k {
	case Standalone:
		return "devsweep update"
	case HomebrewFormula:
		return "brew upgrade devsweep"
	case HomebrewCask:
		return "brew upgrade --cask devsweep-app"
	}
	return ""
}

const appContents = ".app/Contents/"

// DetectInstall classifies the executable from its path as invoked and its path
// with symlinks resolved. It looks only at path shapes, so it never shells out
// to brew.
func DetectInstall(exe, resolved string) InstallKind {
	switch {
	case strings.Contains(exe, appContents):
		return AppBundle
	case strings.Contains(resolved, appContents):
		if inHomebrewBin(exe) {
			return HomebrewCask
		}
		return LinkedToApp
	case strings.Contains(resolved, "/Cellar/"):
		return HomebrewFormula
	}
	return Standalone
}

func inHomebrewBin(path string) bool {
	for _, prefix := range []string{"/opt/homebrew/bin/", "/usr/local/bin/", "/home/linuxbrew/.linuxbrew/bin/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}
