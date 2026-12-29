package handlers

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/sevaho/spectrum/internal/archive"
)

func HandleGetBoard() http.HandlerFunc {
	boardPath := filepath.Join(archive.DataDir, "board.json")

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		raw, err := os.ReadFile(boardPath)
		if os.IsNotExist(err) {
			w.Write([]byte(`{"elements":[]}`))
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Write(raw)
	}
}
