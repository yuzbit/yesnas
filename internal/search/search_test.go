package search

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNeed(t *testing.T) {
	if got := need(""); !slices.Equal(got, basePkgs) {
		t.Error("no runtime kept:", got)
	}
	got := need("onnxruntime-openvino")
	if len(got) != len(basePkgs)+1 || got[len(got)-1] != "onnxruntime-openvino<2" || len(need("onnxruntime")) != len(basePkgs)+1 {
		t.Error("with runtime:", got)
	}
	if slices.Contains(basePkgs, "onnxruntime-openvino") {
		t.Error("basePkgs changed:", basePkgs)
	}
}

func TestExcerpt(t *testing.T) {
	body, norm := tidy("合 同 编号：A-12\n\n甲方 Hello  World")
	if norm != "合同编号：a-12甲方helloworld" {
		t.Fatal(norm)
	}
	for q, want := range map[string]string{"合同": "合 同 编号：A-12 甲方 Hello World", "world": "…方 Hello World", "没有": body} {
		if got := excerpt(body, []string{q}); got != want {
			t.Errorf("%s: %q", q, got)
		}
	}
}

func TestPack(t *testing.T) {
	v := []float32{0.6, -0.8, 0}
	if d := unpack("", pack(v)).dot(v); math.Abs(float64(d)-1) > 0.01 {
		t.Fatal(d)
	}
	if pack(nil) != nil {
		t.Fatal("nil")
	}
}

func TestWork(t *testing.T) {
	for name, want := range map[string]int{"a.PDF": toRead, "~$a.docx": 0, "a.heic": toLook, "a.mp4": toLook, "a.ts": 0, "a.conf": 0} {
		if got := work(name, 1<<20); got != want {
			t.Errorf("%s: %d", name, got)
		}
	}
	if work("icon.png", 900) != 0 {
		t.Error("icon")
	}
}

func TestPatterns(t *testing.T) {
	name, path := patterns([]string{"*.img", "a_b", "x?"})
	if !slices.Equal(name, []string{"%.img", `%a\_b%`, "x_"}) || !slices.Equal(path, []string{"%/%.img", `%a\_b%`, "%/x_"}) {
		t.Fatal(name, path)
	}
}

func TestHear(t *testing.T) {
	now := time.Date(2026, 12, 11, 14, 0, 0, 0, time.Local) // Friday
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.Local) }
	for _, c := range []struct {
		q, hit   string
		from, to time.Time
		big      bool
		rest     string
	}{
		{q: "最近的镜像文件", hit: "a.img"},
		{q: "昨天的照片", hit: "a.HEIC", from: day(12, 10), to: day(12, 11)},
		{q: "上周海边的视频", hit: "a.mp4", from: day(11, 30), to: day(12, 7), rest: "海边"},
		{q: "最近三天的文档", hit: "a.docx", from: day(12, 8)},
		{q: "上个月的 pdf", hit: "a.pdf", from: day(11, 1), to: day(12, 1)},
		{q: "最大的文件", hit: "x", big: true},
		{q: "大视频", hit: "a.mkv", big: true},
		{q: "yesnas 镜像", hit: "a.iso", rest: "yesnas"},
		{q: "最近打包的镜像文件", hit: "a.img"},
		{q: "帮我找一下昨天拍的照片", hit: "a.jpg", from: day(12, 10), to: day(12, 11)},
		{q: "上周下载的安装包", hit: "a.dmg", from: day(11, 30), to: day(12, 7)},
		{q: "recently built disk images", hit: "a.iso"},
		{q: "recent disk images", hit: "a.iso"},
		{q: "photos from yesterday", hit: "a.jpg", from: day(12, 10), to: day(12, 11)},
	} {
		w := hear(c.q, now)
		if w == nil {
			t.Errorf("%s: nil", c.q)
			continue
		}
		at := now.UnixMilli()
		if !c.from.IsZero() {
			at = c.from.UnixMilli()
		}
		if !w.from.Equal(c.from) || !w.to.Equal(c.to) || w.big != c.big || strings.Join(w.rest, " ") != c.rest || !w.holds(Hit{Name: c.hit, Modified: at}) {
			t.Errorf("%s: %+v", c.q, *w)
		}
	}
	if w := hear("超过 2G 的视频", now); w == nil || w.min != 2e9 || len(w.rest) > 0 {
		t.Errorf("%+v", w)
	}
	for _, q := range []string{"合同", "文件", "最近", "*.img 镜像", "今天"} {
		if hear(q, now) != nil {
			t.Error(q)
		}
	}
}

func TestHearKeepsPlaces(t *testing.T) {
	for q, rest := range map[string]string{"上海的照片": "上海", "中山公园的视频": "中山公园", "存储池里的镜像": "存储池"} {
		if w := hear(q, time.Now()); w == nil || strings.Join(w.rest, " ") != rest {
			t.Errorf("%s: %+v", q, w)
		}
	}
}
