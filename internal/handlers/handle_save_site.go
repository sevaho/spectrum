package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/sevaho/spectrum/internal/jobs"
)

func HandleSaveSite(queue *jobs.Queue) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimSpace(r.FormValue("url"))
		if !strings.Contains(raw, "://") {
			raw = "https://" + raw
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.Contains(u.Hostname(), ".") {
			http.Error(w, "not a website URL", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(queue.Submit(u.String()))
	}
}
