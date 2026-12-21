// YesNAS Writer writes the YesNAS system image to a USB drive.
package main

import (
	"embed"
	"log"
	"runtime"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	if helperMain() { // on Windows, the elevated copy that writes a drive for the app (see elevate_windows.go)
		return
	}
	startLog()
	app := NewApp()
	// the page is 620×440 below a hidden Mac title bar; Windows draws its own title bar and frame around it
	width, height := 620, 440
	if runtime.GOOS == "windows" {
		width, height = 636, 450
	}
	err := wails.Run(&options.App{
		Title:            "YesNAS Writer",
		Width:            width,
		Height:           height,
		DisableResize:    true, // a fixed size; with DisableZoom the green button does nothing
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 0, G: 0, B: 0, A: 255},
		OnStartup:        app.startup,
		Bind:             []any{app},
		Windows: &windows.Options{Theme: windows.SystemDefault},
		Mac: &mac.Options{
			TitleBar:             mac.TitleBarHiddenInset(),
			DisableZoom:          true,
			WebviewIsTransparent: true,
			About:                &mac.AboutInfo{Title: "YesNAS Writer", Message: "Writes the YesNAS system image to a USB drive."},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
