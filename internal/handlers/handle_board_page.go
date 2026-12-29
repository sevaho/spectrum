package handlers

import "net/http"

func HandleBoardPage() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		templates.ExecuteTemplate(w, "board.html", nil)
	}
}
