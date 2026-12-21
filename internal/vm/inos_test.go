package vm

import "testing"

func TestKernelRunning(t *testing.T) {
	for _, c := range []struct {
		regs string
		want bool
	}{
		{"RIP=000000007bfe35d3 RFL=00000093 [--S-A-C] CPL=0\nRIP=000000007bfeb951 RFL=00000046\n", false}, // the firmware, as when stuck
		{"RIP=00000000fffcff27 RFL=00000002\n", false},                                                    // just reset
		{"RIP=fffff80425a134ff RFL=00000246 CPL=0\nRIP=00007ffc245ce6e6 RFL=00000202 CPL=3\n", true},      // Windows
		{"", false},
	} {
		if got := kernelRunning(c.regs); got != c.want {
			t.Errorf("kernelRunning(%q) = %v, want %v", c.regs, got, c.want)
		}
	}
}
