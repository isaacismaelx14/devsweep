package updates

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/update"
)

// CachePath is where the passive check is remembered.
func CachePath(home string) string {
	return filepath.Join(home, "Library", "Caches", "devsweep", "update-check.json")
}

// FileCache is an update.Cache stored as a small JSON file.
type FileCache struct{ Path string }

type cacheDoc struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest,omitempty"`
}

// Load implements update.Cache. Anything unreadable counts as no cache.
func (c FileCache) Load() (update.CacheEntry, bool) {
	data, err := os.ReadFile(c.Path)
	if err != nil {
		return update.CacheEntry{}, false
	}
	var doc cacheDoc
	if json.Unmarshal(data, &doc) != nil || doc.CheckedAt.IsZero() {
		return update.CacheEntry{}, false
	}
	return update.CacheEntry{CheckedAt: doc.CheckedAt, Latest: doc.Latest}, true
}

// Save implements update.Cache.
func (c FileCache) Save(e update.CacheEntry) error {
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(cacheDoc{CheckedAt: e.CheckedAt.UTC(), Latest: e.Latest})
	if err != nil {
		return err
	}
	return os.WriteFile(c.Path, data, 0o644)
}

var _ update.Cache = FileCache{}
