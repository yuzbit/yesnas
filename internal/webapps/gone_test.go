package webapps

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

// An app YesNAS installed whose project is gone isn't listed, so it leaves the navigation and can be installed again
func TestGoneNotListed(t *testing.T) {
	s := &Service{}
	s.set([]App{{ID: "photos", Name: "Photos", Upstream: "http://127.0.0.1:18080"}, {ID: "downloads", Name: "Downloads", Upstream: "http://127.0.0.1:18090"}})
	s.Gone = func(id string) bool { return id == "downloads" }
	w := httptest.NewRecorder()
	s.list(w, httptest.NewRequest("GET", "/api/v1/webapps", nil))
	var got []App
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "photos" {
		t.Fatalf("got %+v", got)
	}
}
