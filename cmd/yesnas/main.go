// Command yesnas is the NAS admin backend: it collects local status and serves the API and web pages.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"yesnas/internal/app"
	"yesnas/internal/config"
	"yesnas/internal/files"
	"yesnas/internal/search"
	"yesnas/internal/update"
	"yesnas/internal/vm"
)

func main() {
	// the bundled rclone goes here; Ubuntu's is too old
	_ = os.Setenv("PATH", "/usr/local/lib/yesnas:"+os.Getenv("PATH"))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		slog.Error("yesnas stopped", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	if len(os.Args) == 2 && os.Args[1] == "version" { // used during online upgrade to confirm the new binary runs and the build number matches
		fmt.Println(update.Build)
		return nil
	}
	if len(os.Args) == 2 && os.Args[1] == "version-name" { // the version people see, such as 0.5.1; shown on the boot screen
		fmt.Println(update.Version)
		return nil
	}
	if len(os.Args) == 3 && os.Args[1] == "vm-down" { // asks VMs to shut down first when the NAS powers off
		ctx, cancel := context.WithTimeout(ctx, 80*time.Second)
		defer cancel()
		return vm.Down(ctx, os.Args[2])
	}
	if len(os.Args) > 2 && os.Args[1] == "vm-run" { // runs one VM inside its service: QEMU is started afresh each time the guest restarts
		os.Exit(vm.Run(os.Args[2:]))
	}
	if len(os.Args) == 4 && os.Args[1] == "pdf" { // reads PDFs during search
		return search.PDF(os.Stdout, os.Args[2], os.Args[3])
	}
	if len(os.Args) == 5 && os.Args[1] == "pdf-cover" { // draws the first page for a thumbnail
		px, err := strconv.Atoi(os.Args[4])
		if err != nil {
			return err
		}
		return search.Cover(os.Args[2], os.Args[3], px)
	}
	if len(os.Args) > 4 && os.Args[1] == "confined" { // runs the program that extracts archives
		return files.Confine(os.Args[2], os.Args[3], os.Args[4:])
	}
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	if len(os.Args) > 1 && os.Args[1] == "reset-login" {
		return app.ResetLogin(ctx, cfg)
	}
	return app.Run(ctx, cfg, update.Version)
}
