package containers

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func portOfServer(t *testing.T, h http.HandlerFunc) int {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	_, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	n, _ := strconv.Atoi(p)
	return n
}

func TestAnswers(t *testing.T) {
	ctx := context.Background()
	if !answers(ctx, portOfServer(t, func(w http.ResponseWriter, _ *http.Request) {})) {
		t.Error("a page that replies 200 is ready")
	}
	if !answers(ctx, portOfServer(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/login", http.StatusFound) })) {
		t.Error("a redirect to sign in means the page is up")
	}
	if answers(ctx, portOfServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })) {
		t.Error("502 while the app behind its own proxy starts is not ready")
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := l.Addr().(*net.TCPAddr).Port
	l.Close()
	if answers(ctx, closed) {
		t.Error("nothing listening is not ready")
	}
}
