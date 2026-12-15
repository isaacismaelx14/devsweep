package updates

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/isaacismaelx14/devsweep/internal/update"
)

// Replacer swaps an executable for new bytes without ever leaving a partial
// file at the target: it writes a temp file in the same directory, then renames.
type Replacer struct{}

// Replace implements update.Replacer. The target keeps its permissions, or gets
// 0755 when it cannot be read.
func (Replacer) Replace(path string, data []byte) error {
	mode := os.FileMode(0o755)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm() | 0o111
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".devsweep-update-*")
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("no permission to write in %s, so %s was not replaced: reinstall devsweep, or run this with permission on that directory (%w)",
				filepath.Dir(path), path, err)
		}
		return err
	}
	tmpPath := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(fmt.Errorf("write: %w", err))
	}
	if err := tmp.Chmod(mode); err != nil {
		return fail(err)
	}
	// Flush to disk before the rename, so a crash cannot leave a renamed but empty file.
	if err := tmp.Sync(); err != nil {
		return fail(fmt.Errorf("sync: %w", err))
	}
	if err := tmp.Close(); err != nil {
		return fail(err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("no permission to replace %s: reinstall devsweep, or run this with permission on that directory (%w)", path, err)
		}
		return err
	}
	return nil
}

var _ update.Replacer = Replacer{}
