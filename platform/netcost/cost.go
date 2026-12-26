// Package netcost reports whether the active network is metered.
package netcost

import (
	"context"
	"time"

	"browser/internal/androidenv"
)

// Metered is for background downloads. Unknown cost preserves the
// normal update schedule on systems without a cost provider.
func Metered(ctx context.Context) bool {
	return metered(ctx, androidenv.Active(), androidenv.CurrentNetwork)
}

func metered(ctx context.Context, shell bool, network func() androidenv.Network) bool {
	if shell {
		return network().Metered
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return desktopMetered(ctx)
}
