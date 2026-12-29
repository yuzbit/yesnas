package webapps

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"

	"yesnas/internal/files"
	"yesnas/internal/httpx"
)

// checkSource tells an app's server whether one of its users may read and change a folder, by the same rules as Files.
// Apps that read storage directly do it as root, so they must ask here first.
func (s *Service) checkSource(w http.ResponseWriter, r *http.Request) {
	ctx, ok := s.behalf(w, r)
	if !ok {
		return
	}
	var in struct{ Path string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	out, err := s.Access(ctx, in.Path)
	switch {
	case errors.Is(err, files.ErrPath):
		httpx.Fail(w, http.StatusBadRequest, err.Error())
	case err != nil:
		httpx.Fail(w, http.StatusNotFound, err.Error())
	default:
		w.Header().Set("Cache-Control", "no-store")
		httpx.JSON(w, out)
	}
}

// photosHome tells an app's server where one of its users keeps photos in their personal files, and creates that folder if needed.
func (s *Service) photosHome(w http.ResponseWriter, r *http.Request) {
	ctx, ok := s.behalf(w, r)
	if !ok {
		return
	}
	out, err := s.Home(ctx)
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, out)
}

// members tells an app's server who there is and who may use it. Someone deleted is no longer listed, with a number up to last.
func (s *Service) members(w http.ResponseWriter, r *http.Request) {
	if !s.fromApp(r) {
		httpx.Fail(w, http.StatusUnauthorized, "The app's token or the user isn't accepted")
		return
	}
	list, last, err := s.People(r.Context(), r.PathValue("id"))
	if err != nil {
		slog.Error("list people for a web app", "err", err)
		httpx.Fail(w, http.StatusInternalServerError, "Can't check the permission right now")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, map[string]any{"users": list, "last": last})
}

// behalf returns the context of the user an app's server acts for; when ok is false it has already replied.
// There is no session: the app proves itself with the import token, so this is only answered on this machine.
func (s *Service) behalf(w http.ResponseWriter, r *http.Request) (ctx context.Context, ok bool) {
	ctx, err := r.Context(), error(nil)
	if s.fromApp(r) {
		ctx, ok, err = s.ActAs(ctx, r.Header.Get("X-On-Behalf-Of"))
	}
	if err != nil {
		slog.Error("web app acting for a user", "err", err)
		httpx.Fail(w, http.StatusInternalServerError, "Can't check the permission right now")
		return ctx, false
	}
	if !ok {
		httpx.Fail(w, http.StatusUnauthorized, "The app's token or the user isn't accepted")
	}
	return ctx, ok
}

// fromApp says the request comes from the app's own server: straight from this machine, not through a proxy, with the app's token.
func (s *Service) fromApp(r *http.Request) bool {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() || r.Header.Get("X-Forwarded-For") != "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.apps, func(a App) bool { return a.ID == r.PathValue("id") })
	return i >= 0 && s.apps[i].ImportToken != "" && subtle.ConstantTimeCompare([]byte(s.apps[i].ImportToken), []byte(r.Header.Get("X-Import-Token"))) == 1
}
