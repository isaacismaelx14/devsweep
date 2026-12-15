package update

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	// ChecksumsName is the release asset that lists the sha256 of every tarball.
	ChecksumsName = "checksums.txt"

	binaryName       = "devsweep"
	maxBinaryBytes   = 200 << 20
	maxTarballBytes  = 200 << 20
	maxChecksumBytes = 1 << 20

	defaultNoticeEvery   = 24 * time.Hour
	defaultNoticeTimeout = 2 * time.Second
)

var (
	// ErrNoRelease means the project has no published release yet.
	ErrNoRelease = errors.New("no release found")
	// ErrDevBuild means the binary was built without a version, so there is
	// nothing meaningful to compare or replace.
	ErrDevBuild = errors.New("this is a development build (version dev)")
)

// Release is a published release and where to download its assets.
type Release struct {
	Tag     string
	Version string // the tag without its leading "v"
	Assets  map[string]string
}

// Source finds releases and downloads their assets.
type Source interface {
	// Latest returns the latest release, or ErrNoRelease.
	Latest(ctx context.Context) (Release, error)
	// Download returns the body of url, failing if it exceeds maxBytes.
	Download(ctx context.Context, url string, maxBytes int64) ([]byte, error)
}

// Replacer atomically swaps the executable at path for data.
type Replacer interface {
	Replace(path string, data []byte) error
}

// CacheEntry records the last passive check.
type CacheEntry struct {
	CheckedAt time.Time
	Latest    string
}

// Cache stores the last passive check. A missing or unreadable cache loads as !ok.
type Cache interface {
	Load() (CacheEntry, bool)
	Save(CacheEntry) error
}

// AssetName is the tarball published for a version and architecture.
func AssetName(version, arch string) string {
	return fmt.Sprintf("devsweep_%s_darwin_%s.tar.gz", version, arch)
}

// Service is the self-update use case.
type Service struct {
	// Current is the running version, or "dev".
	Current string
	// Exe is os.Executable() and Resolved the same path with symlinks resolved.
	Exe, Resolved string
	// Arch is runtime.GOARCH.
	Arch     string
	Source   Source
	Replacer Replacer
	Cache    Cache
	Now      func() time.Time
	// NoticeEvery and NoticeTimeout default to 24h and 2s.
	NoticeEvery   time.Duration
	NoticeTimeout time.Duration
}

// Install reports how this executable was installed.
func (s Service) Install() InstallKind { return DetectInstall(s.Exe, s.Resolved) }

// Status is the result of comparing the running version with the latest release.
type Status struct {
	Current, Latest string
	// Available means a newer release exists and its files for this Mac are published.
	Available bool
	// Pending means a newer release exists but is not finished publishing, so it
	// is not offered yet.
	Pending bool
}

// ready reports whether a release carries what an update needs: the tarball for
// this architecture and checksums.txt. A release is created before its assets
// are uploaded, and must not be offered until they are.
func (s Service) ready(rel Release) bool {
	_, tar := rel.Assets[AssetName(rel.Version, s.Arch)]
	_, sums := rel.Assets[ChecksumsName]
	return tar && sums
}

// Check asks for the latest release. A development build never has an update
// available, but still learns what the latest version is.
func (s Service) Check(ctx context.Context) (Status, error) {
	rel, err := s.Source.Latest(ctx)
	if err != nil {
		return Status{}, err
	}
	st := Status{Current: s.Current, Latest: rel.Version}
	if cmp, err := CompareVersions(rel.Version, s.Current); err == nil && cmp > 0 {
		st.Available = s.ready(rel)
		st.Pending = !st.Available
	}
	return st, nil
}

// Outcome is the result of Update.
type Outcome struct {
	// Kind is how devsweep is installed. Anything but Standalone is updated by
	// someone else, and nothing was downloaded.
	Kind     InstallKind
	Updated  bool
	UpToDate bool
	From, To string
}

// Update replaces the running executable with the latest release, after
// verifying the tarball against the release's checksums.txt.
func (s Service) Update(ctx context.Context) (Outcome, error) {
	if kind := s.Install(); kind != Standalone {
		return Outcome{Kind: kind}, nil
	}
	if _, err := parseVersion(s.Current); err != nil {
		return Outcome{}, ErrDevBuild
	}
	rel, err := s.Source.Latest(ctx)
	if err != nil {
		return Outcome{}, err
	}
	out := Outcome{Kind: Standalone, From: s.Current, To: rel.Version}
	if cmp, err := CompareVersions(rel.Version, s.Current); err != nil {
		return Outcome{}, err
	} else if cmp <= 0 {
		out.UpToDate = true
		return out, nil
	}

	name := AssetName(rel.Version, s.Arch)
	tarURL, ok := rel.Assets[name]
	if !ok {
		return Outcome{}, fmt.Errorf("release %s has no %s", rel.Tag, name)
	}
	sumsURL, ok := rel.Assets[ChecksumsName]
	if !ok {
		return Outcome{}, fmt.Errorf("release %s has no %s", rel.Tag, ChecksumsName)
	}
	sumsData, err := s.Source.Download(ctx, sumsURL, maxChecksumBytes)
	if err != nil {
		return Outcome{}, fmt.Errorf("download %s: %w", ChecksumsName, err)
	}
	want, ok := ParseChecksums(sumsData)[name]
	if !ok {
		return Outcome{}, fmt.Errorf("%s has no entry for %s: %w", ChecksumsName, name, ErrChecksumMismatch)
	}
	tgz, err := s.Source.Download(ctx, tarURL, maxTarballBytes)
	if err != nil {
		return Outcome{}, fmt.Errorf("download %s: %w", name, err)
	}
	if err := VerifyChecksum(tgz, want); err != nil {
		return Outcome{}, fmt.Errorf("%s: %w", name, err)
	}
	bin, err := ExtractBinary(tgz, binaryName, maxBinaryBytes)
	if err != nil {
		return Outcome{}, err
	}
	if err := s.Replacer.Replace(s.Resolved, bin); err != nil {
		return Outcome{}, fmt.Errorf("replace %s: %w", s.Resolved, err)
	}
	out.Updated = true
	return out, nil
}

// Notice returns a one-line message when a newer release exists, or "". It is
// meant to run after a command's own output: it checks at most once per
// NoticeEvery (a failed check counts, so an offline machine is not retried on
// every run), gives up after NoticeTimeout, and never returns an error.
func (s Service) Notice(ctx context.Context) string {
	kind := s.Install()
	if _, err := parseVersion(s.Current); err != nil || kind == AppBundle || kind == LinkedToApp {
		return ""
	}
	every, timeout := s.NoticeEvery, s.NoticeTimeout
	if every == 0 {
		every = defaultNoticeEvery
	}
	if timeout == 0 {
		timeout = defaultNoticeTimeout
	}
	now := s.Now()
	if entry, ok := s.Cache.Load(); ok && now.Sub(entry.CheckedAt) < every {
		// No network within the interval, but a release found earlier is still news.
		return s.noticeFor(kind, entry.Latest)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	rel, err := s.Source.Latest(ctx)
	entry := CacheEntry{CheckedAt: now}
	if err == nil && s.ready(rel) {
		entry.Latest = rel.Version
	}
	_ = s.Cache.Save(entry)
	return s.noticeFor(kind, entry.Latest)
}

// noticeFor is the message for a known latest version, or "" when it is not newer.
func (s Service) noticeFor(kind InstallKind, latest string) string {
	if latest == "" {
		return ""
	}
	if cmp, err := CompareVersions(latest, s.Current); err != nil || cmp <= 0 {
		return ""
	}
	msg := fmt.Sprintf("devsweep %s is available (you have %s).", latest, s.Current)
	if cmd := kind.Command(); cmd != "" {
		msg += " Update with: " + cmd
	}
	return msg
}
