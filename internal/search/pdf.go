package search

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

const (
	maxPages = 300
	maxScans = 20
)

type pdfDoc struct {
	Text  string
	Scans int // number of pages without text, at most maxScans
}

// PDF is the yesnas pdf command: it extracts text and writes JSON. PDFium runs in a sandbox and cannot touch the drives.
func PDF(out io.Writer, path, dir string) error {
	return openPDF(path, func(lib pdfium.Pdfium, file references.FPDF_DOCUMENT) error { return readPages(lib, file, out, dir) })
}

// Cover is the yesnas pdf-cover command: the first page as a JPEG that fits in px by px.
func Cover(path, out string, px int) error {
	return openPDF(path, func(lib pdfium.Pdfium, file references.FPDF_DOCUMENT) error {
		_, err := lib.RenderToFile(&requests.RenderToFile{
			RenderPageInPixels: &requests.RenderPageInPixels{Page: requests.Page{ByIndex: &requests.PageByIndex{Document: file}}, Width: px, Height: px},
			OutputFormat:       requests.RenderToFileOutputFormatJPG, OutputTarget: requests.RenderToFileOutputTargetFile,
			OutputQuality: 85, TargetFilePath: out,
		})
		return err
	})
}

func openPDF(path string, use func(pdfium.Pdfium, references.FPDF_DOCUMENT) error) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	conf := wazero.NewRuntimeConfig().WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).WithMemoryLimitPages(8192) // 512 MB
	// compiling takes a few seconds; the result is kept for next time
	if c, err := os.UserCacheDir(); err == nil {
		if cache, err := wazero.NewCompilationCacheWithDir(filepath.Join(c, "yesnas", "pdfium")); err == nil {
			conf = conf.WithCompilationCache(cache)
		}
	}
	pool, err := webassembly.Init(webassembly.Config{MinIdle: 1, MaxIdle: 1, MaxTotal: 1, FSConfig: wazero.NewFSConfig(), RuntimeConfig: conf, Stdout: io.Discard, Stderr: io.Discard})
	if err != nil {
		return err
	}
	defer pool.Close()
	lib, err := pool.GetInstance(time.Minute)
	if err != nil {
		return err
	}
	file, err := lib.OpenDocument(&requests.OpenDocument{File: &b})
	if err != nil {
		return err
	}
	return use(lib, file.Document)
}

func readPages(lib pdfium.Pdfium, file references.FPDF_DOCUMENT, out io.Writer, dir string) error {
	count, err := lib.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: file})
	if err != nil {
		return err
	}
	var doc pdfDoc
	var text strings.Builder
	for i := range min(count.PageCount, maxPages) {
		page := requests.Page{ByIndex: &requests.PageByIndex{Document: file, Index: i}}
		t, err := lib.GetPageText(&requests.GetPageText{Page: page})
		if err == nil {
			text.WriteString(t.Text + "\n")
		}
		if err == nil && len(strings.TrimSpace(t.Text)) >= 20 || doc.Scans >= maxScans {
			if text.Len() > maxBody {
				break
			}
			continue
		}
		doc.Scans++
		if dir == "" {
			continue
		}
		if _, err := lib.RenderToFile(&requests.RenderToFile{
			RenderPageInPixels: &requests.RenderPageInPixels{Page: page, Width: 1600, Height: 1600},
			OutputFormat:       requests.RenderToFileOutputFormatJPG, OutputTarget: requests.RenderToFileOutputTargetFile,
			OutputQuality: 85, TargetFilePath: filepath.Join(dir, fmt.Sprintf("%03d.jpg", i)),
		}); err != nil {
			return err
		}
	}
	doc.Text = text.String()
	return json.NewEncoder(out).Encode(doc)
}
