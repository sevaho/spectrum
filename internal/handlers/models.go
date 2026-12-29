package handlers

import (
	"html/template"

	"github.com/sevaho/spectrum/internal/assets"
)

var templates = template.Must(template.ParseFS(assets.Templates, "templates/*.html"))
