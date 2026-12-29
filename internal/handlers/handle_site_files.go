package handlers

import (
	"net/http"
	"path/filepath"

	"github.com/sevaho/spectrum/internal/archive"
)

// HandleSiteFiles serves a site's folder as is: thumbnails, screenshots, index.json and site.md.
func HandleSiteFiles() http.Handler {
	return http.StripPrefix("/sites/", http.FileServer(http.Dir(filepath.Join(archive.DataDir, "sites"))))
}
