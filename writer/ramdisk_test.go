//go:build imagetest && darwin

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yesnas/writer/internal/disk"
	"yesnas/writer/internal/flash"
	"yesnas/writer/internal/release"
	"yesnas/writer/internal/settings"
)

// TestRAMDisk downloads the latest image and writes it to an attached RAM disk, the way the app does but without
// the password prompt (a RAM disk belongs to the user who attached it):
//
//	diskutil image attach --noMount ram://2600000   # prints /dev/diskN
//	WRITER_RAMDISK=diskN go test -tags imagetest -run RAMDisk -v .
func TestRAMDisk(t *testing.T) {
	id := os.Getenv("WRITER_RAMDISK")
	if id == "" {
		t.Skip("set WRITER_RAMDISK")
	}
	ctx := context.Background()
	r, err := release.Latest(ctx, release.Image)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	path, err := r.Download(ctx, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("image ready in %s: %s", time.Since(start).Round(time.Second), path)

	l, err := disk.List(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	var d *disk.Drive
	for _, x := range l {
		t.Logf("drive %+v", x)
		if x.ID == id {
			x := x
			d = &x
		}
	}
	if d == nil {
		t.Fatalf("%s not listed", id)
	}
	for _, x := range l {
		if x.Bus != "Image" && x.Bus != "USB" && x.Bus != "SD" {
			t.Fatalf("unexpected drive offered: %+v", x)
		}
	}
	if err := disk.Recheck(ctx, *d, path); err != nil {
		t.Fatal(err)
	}
	if err := disk.Unmount(ctx, *d); err != nil {
		t.Fatal(err)
	}
	var out flash.Device
	if os.Getenv("WRITER_AUTHOPEN") != "" {
		out, err = flash.Open(ctx, d.Device)
	} else {
		out, err = os.OpenFile(d.Device, os.O_RDWR, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	start = time.Now()
	if _, err := flash.Write(ctx, in, out, r.File.Size, r.File.SHA256, nil); err != nil {
		t.Fatal(err)
	}
	w := time.Since(start)
	start = time.Now()
	if err := flash.Verify(ctx, out, r.File.Size, r.File.SHA256, nil); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %d bytes in %s, verified in %s", r.File.Size, w.Round(time.Millisecond), time.Since(start).Round(time.Millisecond))
	out.Close()
	var net settings.Settings
	net.Hostname = "ramtest"
	net.Wifi.Enabled, net.Wifi.SSID, net.Wifi.Password, net.Wifi.Country = true, "Test Net", "example-pass", "CN"
	start = time.Now()
	if err := saveSettings(ctx, *d, net); err != nil {
		t.Fatal(err)
	}
	dir, err := disk.Mount(ctx, *d, settings.Label)
	if err != nil {
		t.Fatal(err)
	}
	ini, err := os.ReadFile(filepath.Join(dir, "config.ini"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"enabled = true", "ssid = Test Net", "password = example-pass", "country = CN", "hostname = ramtest"} {
		if !strings.Contains(string(ini), want) {
			t.Fatalf("config.ini lacks %q:\n%s", want, ini)
		}
	}
	t.Logf("settings saved in %s on %s", time.Since(start).Round(time.Millisecond), dir)
	start = time.Now()
	if err := disk.Eject(ctx, *d); err != nil {
		t.Fatal(err)
	}
	t.Logf("ejected after %s", time.Since(start).Round(time.Millisecond))
}
