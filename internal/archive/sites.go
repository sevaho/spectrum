package archive

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// DataDir holds sites/, blobs/ and board.json.
var DataDir = "data"

// Each saved site replays on its own origin, <slug>.<ReplayDomain>, so its JS can use
// root-relative URLs and a service worker as if it were live.
var (
	ReplayDomain = "localhost"
	ReplayScheme = "http"
)

type Site struct {
	Slug    string   `json:"slug"`
	URL     string   `json:"url"`
	Title   string   `json:"title"`
	Host    string   `json:"host"`
	Path    string   `json:"path"`
	Pages   int      `json:"pages"`
	Tech    []string `json:"tech,omitempty"`
	Entry   string   `json:"entry"`
	SavedAt string   `json:"saved_at"`
}

func ListSites() ([]Site, error) {
	paths, err := filepath.Glob(filepath.Join(DataDir, "sites", "*", "meta.json"))
	if err != nil {
		return nil, err
	}
	sites := []Site{}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var s Site
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		sites = append(sites, s)
	}
	sort.Slice(sites, func(i, j int) bool { return sites[i].SavedAt < sites[j].SavedAt })
	return sites, nil
}
