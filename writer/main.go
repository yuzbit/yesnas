// YesNAS Writer writes the YesNAS system image to a USB drive.
package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()
	err := wails.Run(&options.App{
		Title:            "YesNAS Writer",
		Width:            700,
		Height:           440,
		DisableResize:    true, // a fixed size; with DisableZoom the green button does nothing
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 0, G: 0, B: 0, A: 255},
		OnStartup:        app.startup,
		Bind:             []any{app},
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
