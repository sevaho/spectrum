package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/sevaho/spectrum/internal/jobs"
)

func HandleListJobs(queue *jobs.Queue) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(queue.List())
	}
}
