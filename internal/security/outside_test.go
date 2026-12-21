package security

import (
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"testing"

	"yesnas/internal/storage"
)

// The internet restriction has no switch: it is set even on a system that never chose ports, and follows the admin port.
func TestRestrict(t *testing.T) {
	var got struct {
		On    bool
		Ports []int
	}
	l, err := net.Listen("unix", t.TempDir()+"/h.sock")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /system/outside", func(w http.ResponseWriter, r *http.Request) {
		got.Ports = nil
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte("{}"))
	})
	mux.HandleFunc("/version", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(storage.HelperVersion)) })
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()
	was := storage.HelperSocket
	defer func() { storage.HelperSocket = was }()
	storage.HelperSocket = l.Addr().String()

	s := &Service{Admin: func() int { return 8443 }}
	for _, c := range []struct {
		open []int
		no   bool
		want []int
	}{
		{nil, false, []int{80, 443, 8443}},
		{[]int{}, false, []int{8443}},
		{[]int{}, true, []int{}},
		{[]int{2283}, false, []int{2283, 8443}},
	} {
		s.st.Open, s.st.NoAdmin = c.open, c.no
		if err := s.restrict(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !got.On || !s.closed || !slices.Equal(got.Ports, c.want) {
			t.Errorf("open %v: got %+v", c.open, got)
		}
	}
	storage.HelperSocket = t.TempDir() + "/none"
	if s.restrict(t.Context()) == nil || s.closed {
		t.Error("a missing helper must not count as restricted")
	}
}
