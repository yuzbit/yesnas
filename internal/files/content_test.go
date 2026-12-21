package files

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClone(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "a")
	os.MkdirAll(from+"/sub", 0o755)
	os.WriteFile(from+"/sub/x.sh", []byte("hello"), 0o755)
	os.Symlink("sub/x.sh", from+"/link")
	n := 0
	if err := clone(from, dir+"/b", nil, nil, func(k int) error { n += k; return nil }); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(dir + "/b/link")
	st, _ := os.Stat(dir + "/b/sub/x.sh")
	old, _ := os.Stat(from + "/sub/x.sh")
	if l, _ := os.Readlink(dir + "/b/link"); string(b) != "hello" || n != 5 || l != "sub/x.sh" || st.Mode().Perm() != 0o755 || !st.ModTime().Equal(old.ModTime()) {
		t.Error(string(b), n, l, st)
	}
}

func TestPasteRefuses(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(dir+"/a/b", 0o755)
	os.Symlink(dir+"/a/b", dir+"/way")
	s := &Service{shares: fakeShares{"/mnt/a"}, home: "/home/x", exe: "/opt/x"}
	for _, to := range []string{"/a", "/a/b", "/way"} {
		for _, move := range []bool{true, false} {
			if _, err := s.paste(context.Background(), []string{dir + "/a"}, dir+to, move); err == nil {
				t.Error("pasted into itself", to)
			}
		}
	}
}

func TestText(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.txt")
	for _, raw := range []string{"Café ü\r\n", "\xc4\xe3\xba\xc3\n", "\xef\xbb\xbfhi", "\xff\xfeh\x00i\x00", ""} {
		os.WriteFile(p, []byte(raw), 0o640)
		x, err := readText(p)
		if err != nil {
			t.Fatal(raw, err)
		}
		if _, err := saveText(p, x.Text, x.Code, x.Modified); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(p); string(b) != raw {
			t.Errorf("%q became %q (%s)", raw, b, x.Code)
		}
	}
	if _, err := saveText(p, "x", "utf-8", 5); err != errChanged {
		t.Error(err)
	}
	if _, err := saveText(p, "short", "utf-8", 0); err != nil {
		t.Error(err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o640 || st.Size() != 5 {
		t.Error(st)
	}
	os.WriteFile(p, []byte("a\x00b"), 0o600)
	if _, err := readText(p); err == nil {
		t.Error("binary")
	}
	os.WriteFile(p, []byte(strings.Repeat("Café ü!!\n", maxText/8)), 0o600)
	if x, err := readText(p); err != nil || !x.More || x.Write || x.Code != "utf-8" {
		t.Error(err, x.Code, x.More)
	}
}

func TestOffice(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, parts map[string]string) string {
		f, _ := os.Create(filepath.Join(dir, name))
		z := zip.NewWriter(f)
		for k, v := range parts {
			w, _ := z.Create(k)
			w.Write([]byte(v))
		}
		z.Close()
		f.Close()
		return f.Name()
	}
	const r = `xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	b, _, err := readOffice(write("a.docx", map[string]string{
		"word/styles.xml":   `<styles xmlns:w="w"><w:style w:styleId="1"><w:name w:val="heading 1"/></w:style></styles>`,
		"word/document.xml": `<w:document xmlns:w="w"><w:body><w:p><w:pPr><w:pStyle w:val="1"/></w:pPr><w:r><w:t>Title</w:t></w:r></w:p><w:p><w:r><w:rPr><w:b/></w:rPr><w:t>Bold</w:t></w:r><w:del><w:r><w:t>Deleted</w:t></w:r></w:del></w:p><w:tbl><w:tr><w:tc><w:p><w:r><w:t>Cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`,
	}))
	if err != nil || len(b) != 3 || b[0].Kind != "h" || b[0].Runs[0].Text != "Title" || !b[1].Runs[0].Bold || len(b[1].Runs) != 1 || b[2].Rows[0][0] != "Cell" {
		t.Errorf("%v %+v", err, b)
	}
	b, _, err = readOffice(write("a.xlsx", map[string]string{
		"xl/workbook.xml":            `<workbook ` + r + `><sheets><sheet name="Sheet" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<sst><si><t>Name</t></si></sst>`,
		"xl/styles.xml":              `<styleSheet><cellXfs><xf numFmtId="0"/><xf numFmtId="14"/></cellXfs></styleSheet>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="C1" s="1"><v>45292</v></c><c r="D1"><v>0.30000000000000004</v></c></row></sheetData></worksheet>`,
	}))
	if err != nil || len(b) != 2 || strings.Join(b[1].Rows[0], "|") != "Name||2024-01-01|0.3" {
		t.Errorf("%v %+v", err, b)
	}
	os.WriteFile(dir+"/bad.docx", []byte("x"), 0o600)
	if _, _, err := readOffice(dir + "/bad.docx"); err == nil {
		t.Error("bad docx")
	}
}
