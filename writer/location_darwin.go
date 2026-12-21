package main

import "os/exec"

// OpenLocationSettings opens Privacy & Security → Location Services, where the user can let Writer see Wi-Fi names.
func (a *App) OpenLocationSettings() {
	_ = exec.Command("/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?Privacy_LocationServices").Start()
}
