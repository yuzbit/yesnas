//go:build !darwin && !windows

package netcheck

import "context"

const canProbe = false

func answers(context.Context, string) bool { return false }
