//go:build !darwin && !windows

package main

// OpenLocationSettings does nothing where Wi-Fi names need no permission.
func (a *App) OpenLocationSettings() {}
