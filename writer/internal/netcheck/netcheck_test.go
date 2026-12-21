package netcheck

import (
	"context"
	"testing"
)

func TestBadAddress(t *testing.T) {
	for _, a := range []string{"", "192.168.1.5", "300.1.1.1/24", "fe80::1/64"} {
		if Check(context.Background(), a, "") != nil {
			t.Errorf("%q: want nil", a)
		}
	}
}

func TestOtherNetwork(t *testing.T) {
	// a documentation range no Mac is on
	r := Check(context.Background(), "203.0.113.7/24", "203.0.113.1")
	if r == nil || r.OnNetwork || r.InUse || r.RouterSilent {
		t.Fatalf("got %+v", r)
	}
}
