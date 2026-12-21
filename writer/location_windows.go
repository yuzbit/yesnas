package main

import "golang.org/x/sys/windows"

// OpenLocationSettings opens Settings → Privacy & security → Location, where "Let desktop apps access your
// location" lets Writer see Wi-Fi names on Windows 11 24H2 and later.
func (a *App) OpenLocationSettings() {
	verb, _ := windows.UTF16PtrFromString("open")
	uri, _ := windows.UTF16PtrFromString("ms-settings:privacy-location")
	_ = windows.ShellExecute(0, verb, uri, nil, nil, windows.SW_SHOWNORMAL)
}
