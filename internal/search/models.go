package search

import (
	"log/slog"
	"net/http"
	"slices"

	"yesnas/internal/httpx"
)

// The recognition service keeps the models for itself and for apps that use it, such as a photo app that recognizes faces.

// faces is the face model that goes with each search model. The photo app uses the same pairs.
var faces = map[string]string{"clipstral-1b": "antelopev2", "chinese-clip-vit-b-16": "buffalo_l", "chinese-clip-vit-l-14": "antelopev2", "chinese-clip-vit-h-14": "antelopev2"}

func searchModel(id string) bool {
	return slices.ContainsFunc(catalog, func(m model) bool { return m.ID == id && m.Kind == "clip" })
}

// fetchModel downloads a model in the background; its progress is in the status.
func (s *Service) fetchModel(w http.ResponseWriter, r *http.Request) { s.change(w, r, "/download") }

// dropModel deletes a model to free the space: a face model, which only apps use, or a search model not in use.
func (s *Service) dropModel(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("id") == s.prefs().Model {
		httpx.Fail(w, http.StatusConflict, "Smart recognition uses this model")
		return
	}
	s.change(w, r, "")
}

func (s *Service) change(w http.ResponseWriter, r *http.Request, action string) {
	id := r.PathValue("id")
	if !slices.ContainsFunc(catalog, func(m model) bool { return m.ID == id }) {
		httpx.Fail(w, http.StatusBadRequest, "Unknown model")
		return
	}
	if err := s.ask(r.Context(), r.Method, "/models/"+id+action, "", nil, nil); err != nil {
		slog.Warn("recognition model", "model", id, "err", err)
		httpx.Fail(w, http.StatusConflict, "The recognition service isn't running")
		return
	}
	if s.Switched != nil {
		s.Switched()
	}
	httpx.JSON(w, struct{}{})
}
