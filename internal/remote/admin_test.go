package remote

import (
	"context"
	"slices"
	"testing"
)

type seenGW struct {
	fakeGW
	ports *[]uint16
}

func (g seenGW) AddPortMappingCtx(_ context.Context, _ string, port uint16, _ string, _ uint16, _ string, _ bool, _ string, _ uint32) error {
	*g.ports = append(*g.ports, port)
	return nil
}

// With the admin page closed to the internet, turning UPnP on tries an open port instead of the admin page port.
func TestTryPortAdminClosed(t *testing.T) {
	was := findGateway
	defer func() { findGateway = was }()
	var seen []uint16
	findGateway = func(context.Context) (gateway, error) { return seenGW{ports: &seen}, nil }
	s := &Service{port: func() int { return 443 }, AdminOpen: func() bool { return false }, Ports: func() []int { return []int{6881, 3007} }}
	if err := s.tryPort(t.Context()); err != nil || !slices.Equal(seen, []uint16{6881}) {
		t.Errorf("err %v, opened %v", err, seen)
	}
	seen, s.Ports = nil, func() []int { return nil }
	if err := s.tryPort(t.Context()); err != nil || len(seen) != 0 {
		t.Errorf("no ports: err %v, opened %v", err, seen)
	}
	s.AdminOpen = func() bool { return true }
	if err := s.tryPort(t.Context()); err != nil || !slices.Equal(seen, []uint16{443}) {
		t.Errorf("admin open: err %v, opened %v", err, seen)
	}
}
