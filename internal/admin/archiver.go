package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
)

const multiverse = "/etc/apt/sources.list.d/yesnas-multiverse.sources"

// archiver installs 7-Zip and its RAR part. RAR is in Ubuntu's multiverse, which the YesNAS image comes without.
func archiver(ctx context.Context) error {
	apt := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "apt-get", append([]string{"-q", "-o", "DPkg::Lock::Timeout=120"}, args...)...)
		cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
		out, err := cmd.CombinedOutput()
		if err != nil {
			slog.Warn("apt-get", "args", args, "out", string(out))
		}
		return err
	}
	known := func() bool {
		out, err := exec.CommandContext(ctx, "apt-cache", "show", "--no-all-versions", "7zip-rar").Output()
		return err == nil && len(out) > 0
	}
	if !known() {
		b, _ := os.ReadFile("/etc/os-release")
		code := ""
		for line := range strings.Lines(string(b)) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "VERSION_CODENAME="); ok {
				code = strings.Trim(v, `"`)
			}
		}
		if code != "" && strings.Contains(string(b), "\nID=ubuntu\n") {
			text := fmt.Sprintf("# Written by YesNAS: the RAR part of 7-Zip is here\nTypes: deb\nURIs: http://archive.ubuntu.com/ubuntu\nSuites: %[1]s %[1]s-updates %[1]s-security\nComponents: multiverse\nSigned-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg\n", code)
			if err := write(multiverse, text); err != nil {
				return err
			}
		}
		if err := apt("update"); err != nil {
			slog.Warn("apt-get update", "err", err) // one source failing doesn't matter if the package is there
		}
	}
	pkgs := []string{"7zip"}
	if known() {
		pkgs = append(pkgs, "7zip-rar")
	}
	if err := apt(append([]string{"install", "-y", "--no-install-recommends"}, pkgs...)...); err != nil {
		return errors.New("Couldn't download the tool that extracts archives. Check that the NAS is online, then try again")
	}
	return nil
}
