package netcheck

import (
	"context"
	"os/exec"
	"strings"
)

const canProbe = true

// answers reports whether a device is at ip: a ping reply, or, for devices that ignore ping, an entry in the ARP
// table, which the ping's own lookup fills in whenever the device exists on this network.
func answers(ctx context.Context, ip string) bool {
	if exec.CommandContext(ctx, "/sbin/ping", "-n", "-q", "-c", "2", "-i", "0.3", "-t", "2", ip).Run() == nil {
		return true
	}
	out, err := exec.CommandContext(ctx, "/usr/sbin/arp", "-n", ip).Output()
	return err == nil && strings.Contains(string(out), " at ") && !strings.Contains(string(out), "incomplete")
}
