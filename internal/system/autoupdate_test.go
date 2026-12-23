package system

import (
	"testing"
	"time"
)

func TestNight(t *testing.T) {
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, time.UTC) }
	why := ""
	busy := func() string { return why }
	var n night
	check := func(name string, now time.Time, want step) {
		t.Helper()
		if got, _ := n.next(now, busy); got != want {
			t.Errorf("%s: got %d, want %d", name, got, want)
		}
	}
	check("before the hour", at(1, 5, 59), rest)
	check("in the hour", at(1, 6, 0), try)
	n.done = at(1, 6, 0).Format(time.DateOnly)
	check("once a day", at(1, 6, 5), rest)
	check("after a finished try", at(1, 7, 0), rest)

	why = "a virtual machine is running"
	check("busy", at(2, 6, 0), rest)
	why = ""
	check("free again within the hour", at(2, 6, 30), try)

	why = "a virtual machine is running"
	check("busy", at(3, 6, 0), rest)
	check("busy to the end", at(3, 6, 55), rest)
	if got, w := n.next(at(3, 7, 0), busy); got != skipped || w != why {
		t.Error("the reason is told after the hour", got, w)
	}
	check("told once", at(3, 7, 5), rest)
	why = ""
	check("next day", at(4, 6, 0), try)
}
