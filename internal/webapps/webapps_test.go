package webapps

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// the app always hears from YesNAS who is signed in, never from the browser
func TestTellUser(t *testing.T) {
	var got []string
	app := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Values(userHeader) }))
	defer app.Close()
	s := &Service{}
	s.set([]App{{ID: "photos", Name: "Photos", Upstream: app.URL}})
	for _, c := range []struct {
		user func(*http.Request, string) (int64, bool)
		want string
	}{
		{func(*http.Request, string) (int64, bool) { return 2, true }, "2"},
		{func(*http.Request, string) (int64, bool) { return 0, true }, "0"},
		{func(*http.Request, string) (int64, bool) { return 0, false }, ""},
		{nil, ""},
	} {
		s.User, got = c.user, nil
		r := httptest.NewRequest("GET", "/apps/photos/api/x", nil)
		r.Header.Set(userHeader, "1")
		s.serve(httptest.NewRecorder(), r)
		if c.want == "" && len(got) != 0 || c.want != "" && (len(got) != 1 || got[0] != c.want) {
			t.Errorf("got %v, want %q", got, c.want)
		}
	}
}
