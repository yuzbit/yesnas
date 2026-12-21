package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/huin/goupnp"
	"github.com/huin/goupnp/dcps/internetgateway2"
)

// gateway is the router's port-mapping interface; all three versions use the same methods.
type gateway interface {
	GetExternalIPAddressCtx(ctx context.Context) (string, error)
	AddPortMappingCtx(ctx context.Context, host string, port uint16, proto string, inner uint16, client string, on bool, desc string, lease uint32) error
	DeletePortMappingCtx(ctx context.Context, host string, port uint16, proto string) error
	GetServiceClient() *goupnp.ServiceClient
}

const lease = 3600

var errInUse = errors.New("in use on the router")

// findGateway looks for a UPnP-capable router on the LAN.
var findGateway = func(ctx context.Context) (gateway, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	found := make(chan []gateway, 3)
	go func() { l, _, _ := internetgateway2.NewWANIPConnection2ClientsCtx(ctx); found <- asGateways(l) }()
	go func() { l, _, _ := internetgateway2.NewWANIPConnection1ClientsCtx(ctx); found <- asGateways(l) }()
	go func() { l, _, _ := internetgateway2.NewWANPPPConnection1ClientsCtx(ctx); found <- asGateways(l) }()
	var first gateway
	for range 3 {
		for _, g := range <-found {
			if ip, err := g.GetExternalIPAddressCtx(ctx); err == nil && ip != "" && ip != "0.0.0.0" {
				return g, nil // some routers list connections that are not in use
			}
			first = g
		}
	}
	if first == nil {
		return nil, errors.New("No router with UPnP was found. Turn on UPnP in your router.")
	}
	return first, nil
}

func asGateways[T gateway](l []T) (out []gateway) {
	for _, x := range l {
		out = append(out, x)
	}
	return out
}

// openPorts opens a port on the router for each protocol asked for
func openPorts(ctx context.Context, g gateway, self string, port int, tcp, udp bool) error {
	if tcp {
		if err := openPort(ctx, g, self, port); err != nil {
			return err
		}
	}
	if udp {
		return openProto(ctx, g, self, port, "UDP")
	}
	return nil
}

// closePort takes the mappings of a port away for the protocols asked for; false when the router kept one
func closePort(ctx context.Context, g gateway, port int, tcp, udp bool) bool {
	ok := true
	for proto, on := range map[string]bool{"TCP": tcp, "UDP": udp} {
		if on {
			if e := g.DeletePortMappingCtx(ctx, "", uint16(port), proto); e != nil && !strings.Contains(e.Error(), "714") {
				ok = false
			}
		}
	}
	return ok
}

func openPort(ctx context.Context, g gateway, self string, port int) error {
	return openProto(ctx, g, self, port, "TCP")
}

func openProto(ctx context.Context, g gateway, self string, port int, proto string) error {
	add := func(life uint32) error {
		return g.AddPortMappingCtx(ctx, "", uint16(port), proto, uint16(port), self, true, "YesNAS", life)
	}
	err := add(lease)
	if err != nil && strings.Contains(err.Error(), "725") { // only permanent mappings are supported
		err = add(0)
	}
	if err == nil {
		return nil
	}
	slog.Warn("upnp", "client", self, "port", port, "err", err)
	switch {
	case strings.Contains(err.Error(), "718"), strings.Contains(err.Error(), "729"): // by another device, or by the router itself
		return errInUse
	case strings.Contains(err.Error(), "606") && port < 1024: // most routers refuse ports below 1024 over UPnP
		return fmt.Errorf("The router doesn't allow opening ports below 1024 automatically. Use a different port, or forward %d by hand in your router.", port)
	case strings.Contains(err.Error(), "606"):
		return errors.New("The router doesn't allow opening ports automatically")
	}
	return errors.New("The router didn't accept the port mapping")
}

var shared = netip.MustParsePrefix("100.64.0.0/10")

// public means the internet can connect directly to this address.
func public(s string) bool {
	ip, err := netip.ParseAddr(s)
	return err == nil && ip.IsGlobalUnicast() && !ip.IsPrivate() && !shared.Contains(ip)
}
