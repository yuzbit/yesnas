//go:build !darwin && !windows

package wifi

import "context"

// List is not available here yet; the name is typed instead.
func List(ctx context.Context, quick bool) ([]Network, error) { return nil, nil }
