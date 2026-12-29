package handlers

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/sevaho/spectrum/internal/archive"
)

// HandleOpenSite redirects to the site's own origin, where it replays.
func HandleOpenSite() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, port, _ := strings.Cut(r.Host, ":")
		if port != "" {
			port = ":" + port
		}
		raw, err := os.ReadFile(filepath.Join(archive.DataDir, "sites", filepath.Base(r.PathValue("slug")), "meta.json"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		var s archive.Site
		if err := json.Unmarshal(raw, &s); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, archive.ReplayScheme+"://"+s.Slug+"."+archive.ReplayDomain+port+s.Path, http.StatusFound)
	}
}
