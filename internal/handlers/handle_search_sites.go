package handlers

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/sevaho/spectrum/internal/archive"
)

// HandleSearchSites ranks sites by title, URL and tech first, then page text.
func HandleSearchSites() http.HandlerFunc {
	// ponytail: scans every index.json per query (fine for hundreds of sites); SQLite FTS if it gets slow.
	return func(w http.ResponseWriter, r *http.Request) {
		terms := strings.Fields(strings.ToLower(r.URL.Query().Get("q")))
		sites, err := archive.ListSites()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		type hit struct {
			Slug    string   `json:"slug"`
			Title   string   `json:"title"`
			Tech    []string `json:"tech"`
			Snippet string   `json:"snippet"`
			score   int
		}
		hits := []hit{}
		for _, site := range sites {
			idx, _ := archive.LoadIndex(site.Slug)
			head := strings.ToLower(strings.Join(append([]string{site.Title, site.URL}, site.Tech...), " "))
			var text strings.Builder
			for _, p := range idx.Pages {
				text.WriteString(p.Markdown + "\n")
			}
			body := strings.ToLower(text.String())
			h := hit{Slug: site.Slug, Title: site.Title, Tech: site.Tech}
			for _, t := range terms {
				switch {
				case strings.Contains(head, t):
					h.score += 10
				case strings.Contains(body, t):
					h.score++
				default:
					h.score = -1
				}
				if h.score < 0 {
					break
				}
				if i := strings.Index(body, t); i >= 0 && h.Snippet == "" {
					from, to := max(i-60, 0), min(i+100, len(body))
					h.Snippet = strings.ToValidUTF8(strings.ReplaceAll(text.String()[from:to], "\n", " "), "")
				}
			}
			if h.score > 0 {
				hits = append(hits, h)
			}
		}
		sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(hits[:min(len(hits), 30)])
	}
}
