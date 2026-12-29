package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/sevaho/spectrum/internal/archive"
)

func HandleUpdateBoard() http.HandlerFunc {
	boardPath := filepath.Join(archive.DataDir, "board.json")

	return func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || !json.Valid(raw) {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		// Write-then-rename so a crash mid-save never leaves a truncated board.
		tmp := boardPath + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o644); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := os.Rename(tmp, boardPath); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
