package handlers

import (
	"net/http"

	"github.com/sevaho/spectrum/internal/archive"
)

func HandleComparePage() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sites, err := archive.ListSites()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		picked := map[string]bool{}
		for _, slug := range r.URL.Query()["s"] {
			picked[slug] = true
		}
		var selected []archive.Site
		for _, s := range sites {
			if picked[s.Slug] {
				selected = append(selected, s)
			}
		}
		templates.ExecuteTemplate(w, "compare.html", map[string]any{"Sites": sites, "Picked": picked, "Selected": selected})
	}
}
