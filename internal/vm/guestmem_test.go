package vm

import (
	"math"
	"testing"
)

func TestGuestUsed(t *testing.T) {
	const gb = 1 << 30
	none := uint64(math.MaxUint64)
	for _, c := range []struct {
		st   map[string]uint64
		want int64
	}{
		{map[string]uint64{"stat-total-memory": 4 * gb, "stat-available-memory": 3 * gb, "stat-free-memory": gb}, gb},
		{map[string]uint64{"stat-total-memory": 4 * gb, "stat-available-memory": none, "stat-free-memory": 2 * gb}, 2 * gb},
		{map[string]uint64{"stat-total-memory": none, "stat-free-memory": gb}, 0},
		{map[string]uint64{}, 0},
	} {
		if got := guestUsed(c.st); got != c.want {
			t.Errorf("%v: got %d, want %d", c.st, got, c.want)
		}
	}
}
