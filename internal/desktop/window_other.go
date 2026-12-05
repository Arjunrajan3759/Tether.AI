//go:build !windows

package desktop

import (
	"context"
	"fmt"
)

func Run(ctx context.Context, options Options) error {
	return fmt.Errorf("native desktop mode currently supports Windows; run without --desktop and open the local URL on this platform")
}
