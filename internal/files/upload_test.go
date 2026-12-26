package files

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yesnas/internal/tasks"
)

type fakeJobs struct {
	running []tasks.Progress
	settle  func(string, int64) error
}

func (*fakeJobs) BeginProgress(string, string, string) (func(float64), func(error)) { return nil, nil }
func (*fakeJobs) BeginGate(string, string, string) (func(float64), *tasks.Gate, func(error)) {
	return nil, nil, nil
}
func (f *fakeJobs) Track(_ string, l []tasks.Progress, s func(string, int64) error) {
	f.running, f.settle = l, s
}

type opened struct {
	ID    string
	Files []slot
}

func TestResume(t *testing.T) {
	dir, jobs, touched := t.TempDir(), &fakeJobs{}, 0
	u := newUploads(nil, jobs, func(context.Context, string) { touched++ })
	mux := http.NewServeMux()
	u.routes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	data := bytes.Repeat([]byte("0123456789"), 100_000)
	call := func(method, path string, body []byte) (int, []byte) {
		req, _ := http.NewRequest(method, srv.URL+upBase+path, bytes.NewReader(body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var b bytes.Buffer
		_, _ = b.ReadFrom(res.Body)
		return res.StatusCode, b.Bytes()
	}
	start := func(batch string, files ...string) (int, opened) {
		code, b := call("POST", "", []byte(fmt.Sprintf(`{"batch":%q,"dir":%q,"files":[%s]}`, batch, dir, strings.Join(files, ","))))
		var o opened
		_ = json.Unmarshal(b, &o)
		return code, o
	}
	big := fmt.Sprintf(`{"name":"a.bin","size":%d,"modified":5}`, len(data))
	small := `{"name":"b.txt","size":2,"modified":6}`

	_, o := start("", big, small)
	if code, _ := call("PUT", "/"+o.ID+"/1?offset=0", []byte("hi")); code != 204 {
		t.Fatal(code)
	}
	// send part and then stall, like a network loss: the server does not know the connection is gone yet
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	const sent = 400_000
	fmt.Fprintf(c, "PUT %s/%s/0?offset=0 HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n", upBase, o.ID, len(data))
	_, _ = c.Write(data[:sent])
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && u.list[0].Files[0].got.Load() < sent; {
		time.Sleep(5 * time.Millisecond)
	}
	u.report(time.Second)
	if len(jobs.running) != 1 || jobs.running[0].Pct < 39 || jobs.running[0].Pct > 41 {
		t.Fatal(jobs.running)
	}

	// select the same files again: continue the same batch; uploaded ones are not sent again
	begin := time.Now()
	_, b := call("GET", "/"+o.ID+"/0", nil)
	if !strings.Contains(string(b), `"offset":400000`) || time.Since(begin) > 5*time.Second {
		t.Fatal(string(b), time.Since(begin))
	}
	_, again := start("", big, small)
	if again.ID != o.ID || again.Files[0].Offset != sent || again.Files[0].Done || !again.Files[1].Done {
		t.Fatal(again)
	}
	if code, _ := start(o.ID, `{"name":"a.bin","size":9,"modified":5}`); code != 409 {
		t.Error("a changed file was accepted", code)
	}
	if code, _ := call("PUT", "/"+o.ID+"/0?offset=0", data); code != 412 {
		t.Error("wrong offset accepted", code)
	}
	if code, _ := call("PUT", fmt.Sprintf("/%s/0?offset=%d", o.ID, sent), data[sent:]); code != 204 {
		t.Fatal(code)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "a.bin")); !bytes.Equal(got, data) {
		t.Error("content differs", len(got))
	}
	u.report(time.Second)
	if len(jobs.running) != 0 || jobs.settle(o.ID, 0) != nil || touched != 2 {
		t.Error("not finished", jobs.running, touched)
	}

	// on cancel, delete what was not finished
	_, o = start("", big)
	_, _ = call("PUT", "/"+o.ID+"/0?offset=0", data[:10])
	_, _ = call("DELETE", "/"+o.ID, nil)
	if code, _ := call("PUT", "/"+o.ID+"/0?offset=10", data[10:]); code != 404 {
		t.Error("cancelled upload continues", code)
	}
	if l, _ := os.ReadDir(dir); len(l) != 2 {
		t.Error("leftover files", l)
	}
}

func TestUploadFolder(t *testing.T) {
	dir, jobs := t.TempDir(), &fakeJobs{}
	_ = os.Mkdir(filepath.Join(dir, "Photos"), 0o755)
	u := newUploads(nil, jobs, func(_ context.Context, p string) { t.Error("touched", p) })
	mux := http.NewServeMux()
	u.routes(mux)
	put := func(id string, n int, body string) int {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("PUT", fmt.Sprintf("%s/%s/%d?offset=0", upBase, id, n), strings.NewReader(body)))
		return w.Code
	}
	files := func() []*piece {
		return []*piece{{Name: "Photos/a.txt", Size: 1}, {Name: "Photos/2024/a.txt", Size: 2}, {Name: "Photos/2024/été/b.txt", Size: 3}}
	}
	for _, bad := range []string{"../a", "Photos/../../a", "/a", "Photos//a", "a/"} {
		if _, _, err := u.open(wanted{Dir: dir, Files: []*piece{{Name: bad}}}); err == nil {
			t.Error("accepted", bad)
		}
		if _, _, err := u.open(wanted{Dir: dir, Dirs: []string{bad}}); err == nil {
			t.Error("accepted folder", bad)
		}
	}
	id, _, err := u.open(wanted{Dir: dir, Files: files(), Dirs: []string{"Photos/Empty"}})
	if err != nil {
		t.Fatal(err)
	}
	if put(id, 0, "1") != 204 || put(id, 1, "22") != 204 {
		t.Fatal("put failed")
	}
	u.report(time.Second)
	if p := jobs.running[0]; p.Name != "Upload Photos (3 files)" || !p.Folder {
		t.Error(p)
	}
	// select the same folder again, continue, and it is still in the original place
	again, slots, err := u.open(wanted{Batch: id, Files: files()})
	if err != nil || again != id || !slots[0].Done || !slots[1].Done || slots[2].Done {
		t.Fatal(again, slots, err)
	}
	if put(id, 2, "333") != 204 {
		t.Fatal("put failed")
	}
	for name, want := range map[string]string{"a.txt": "1", "2024/a.txt": "22", "2024/été/b.txt": "333"} {
		if got, _ := os.ReadFile(filepath.Join(dir, "Photos 2", name)); string(got) != want {
			t.Error(name, string(got))
		}
	}
	if !exists(filepath.Join(dir, "Photos 2/Empty")) {
		t.Error("empty folder missing")
	}
	if l, _ := os.ReadDir(filepath.Join(dir, "Photos")); len(l) != 0 {
		t.Error("mixed into the existing folder", l)
	}
	u.report(time.Second)

	// only empty folders; on cancel no empty folder is left
	if id, _, err := u.open(wanted{Dir: dir, Dirs: []string{"Empty folder"}}); id != "" || err != nil || !exists(filepath.Join(dir, "Empty folder")) || len(u.list) != 0 {
		t.Error(id, err)
	}
	id, _, _ = u.open(wanted{Dir: dir, Files: []*piece{{Name: "x/y/z", Size: 1}, {Name: "x/w", Size: 1}}})
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("DELETE", upBase+"/"+id, nil))
	if exists(filepath.Join(dir, "x")) {
		t.Error("folder left after cancel")
	}
}

// A backup sends into month folders that may be there already, and the files keep their own dates.
func TestUploadDated(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "2024-05"), 0o775); err != nil {
		t.Fatal(err)
	}
	u := newUploads(nil, &fakeJobs{}, func(context.Context, string) { t.Error("a file in a folder was recorded as used") })
	mux := http.NewServeMux()
	u.routes(mux)
	taken := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	for _, dated := range []bool{true, false} {
		name := fmt.Sprintf("2024-05/%v.jpg", dated)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", upBase, strings.NewReader(fmt.Sprintf(
			`{"dir":%q,"replace":["2024-05"],"dates":%v,"files":[{"name":%q,"size":2,"modified":%d}]}`, dir, dated, name, taken.UnixMilli()))))
		var o opened
		if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil || w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		w = httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("PUT", fmt.Sprintf("%s/%s/0?offset=0", upBase, o.ID), strings.NewReader("hi")))
		if w.Code != 204 {
			t.Fatal(w.Code, w.Body)
		}
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if st.ModTime().Equal(taken) != dated {
			t.Errorf("dated %v: %v", dated, st.ModTime())
		}
	}
}
