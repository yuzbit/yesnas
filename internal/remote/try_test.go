package remote

import (
	"context"
	"errors"
	"testing"

	"github.com/huin/goupnp"
)

type fakeGW struct{ err error }

func (fakeGW) GetExternalIPAddressCtx(context.Context) (string, error) { return "203.0.113.7", nil }
func (g fakeGW) AddPortMappingCtx(context.Context, string, uint16, string, uint16, string, bool, string, uint32) error {
	return g.err
}
func (fakeGW) DeletePortMappingCtx(context.Context, string, uint16, string) error { return nil }
func (fakeGW) GetServiceClient() *goupnp.ServiceClient                            { return &goupnp.ServiceClient{} }

// The UPnP switch turns on only when the router opens the admin page port.
func TestTryPort(t *testing.T) {
	was := findGateway
	defer func() { findGateway = was }()
	s := &Service{port: func() int { return 9443 }}
	for _, c := range []struct {
		gw   gateway
		find error
		want string
	}{
		{fakeGW{}, nil, ""},
		{fakeGW{errors.New("SOAP fault 729 ConflictWithOtherMechanisms")}, nil, "Port 9443 is in use. Use a different port."},
		{fakeGW{errors.New("SOAP fault 606")}, nil, "The router doesn't allow opening ports automatically"},
		{nil, errors.New("No router with UPnP was found. Turn on UPnP in your router."), "No router with UPnP was found. Turn on UPnP in your router."},
	} {
		findGateway = func(context.Context) (gateway, error) { return c.gw, c.find }
		err := s.tryPort(t.Context())
		if got := ""; err != nil {
			got = err.Error()
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		} else if c.want != "" {
			t.Errorf("no error, want %q", c.want)
		}
	}
	s.port = func() int { return 443 }
	findGateway = func(context.Context) (gateway, error) { return fakeGW{errors.New("SOAP fault 606")}, nil }
	if err := s.tryPort(t.Context()); err == nil || err.Error() != "The router doesn't allow opening ports below 1024 automatically. Use a different port, or forward 443 by hand in your router." {
		t.Errorf("443: %v", err)
	}
	s.port = func() int { return 0 }
	if s.tryPort(t.Context()) == nil {
		t.Error("HTTPS not running")
	}
}
