// Package updates is the adapter for self-update: the GitHub releases source,
// the atomic executable replacer and the passive-check cache.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/update"
)

// DefaultRepo is where releases are published.
const DefaultRepo = "isaacismaelx14/devsweep"

const defaultAPIBase = "https://api.github.com"

// GitHub is an update.Source backed by the GitHub releases API.
type GitHub struct {
	// Repo is "owner/name" (default DefaultRepo).
	Repo string
	// APIBase defaults to https://api.github.com; tests point it at httptest.
	APIBase   string
	Client    *http.Client
	UserAgent string
}

// NewGitHub returns a source for the project's releases with a client that has
// no timeout of its own: callers bound each call with a context.
func NewGitHub(version string) *GitHub {
	return &GitHub{Repo: DefaultRepo, Client: &http.Client{}, UserAgent: "devsweep/" + version}
}

type releaseDoc struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func (g *GitHub) get(ctx context.Context, url, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	if g.UserAgent != "" {
		req.Header.Set("User-Agent", g.UserAgent)
	}
	client := g.Client
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(req)
}

// Latest implements update.Source. The "latest" endpoint never returns drafts or
// pre-releases; a 404 means there is no release yet.
func (g *GitHub) Latest(ctx context.Context) (update.Release, error) {
	repo, base := g.Repo, g.APIBase
	if repo == "" {
		repo = DefaultRepo
	}
	if base == "" {
		base = defaultAPIBase
	}
	resp, err := g.get(ctx, fmt.Sprintf("%s/repos/%s/releases/latest", base, repo), "application/vnd.github+json")
	if err != nil {
		return update.Release{}, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return update.Release{}, update.ErrNoRelease
	case resp.StatusCode != http.StatusOK:
		return update.Release{}, fmt.Errorf("github: %s", resp.Status)
	}
	var doc releaseDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&doc); err != nil {
		return update.Release{}, fmt.Errorf("github: decode release: %w", err)
	}
	if doc.TagName == "" {
		return update.Release{}, errors.New("github: release has no tag")
	}
	rel := update.Release{Tag: doc.TagName, Version: strings.TrimPrefix(doc.TagName, "v"), Assets: map[string]string{}}
	for _, a := range doc.Assets {
		rel.Assets[a.Name] = a.URL
	}
	return rel, nil
}

// Download implements update.Source.
func (g *GitHub) Download(ctx context.Context, url string, maxBytes int64) ([]byte, error) {
	resp, err := g.get(ctx, url, "application/octet-stream")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("download: response larger than %d bytes", maxBytes)
	}
	return data, nil
}

var _ update.Source = (*GitHub)(nil)

// compile-time guard so the unused import of time stays honest in tests.
var _ = time.Second
