//go:build !windows

package desktop

import (
	"context"
	"fmt"
)

func Run(ctx context.Context, options Options) error {
	return fmt.Errorf("native desktop mode currently supports Windows; run without --desktop and open the local URL on this platform")
}

func Supervise(args []string) error {
	return fmt.Errorf("desktop process supervision requires Windows")
}
func StartOllama(ctx context.Context, logPath string, ready func(context.Context, string) error) (string, func(), error) {
	return "", nil, fmt.Errorf("managed desktop Ollama requires Windows")
}
