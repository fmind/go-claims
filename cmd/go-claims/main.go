// Command go-claims runs Go black-box acceptance tests and emits deterministic living specs.
package main

import (
	"context"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"github.com/fmind/go-claims/internal/cli"
)

func main() {
	signal.Ignore(syscall.SIGPIPE)
	ctx, cancel := context.WithCancel(context.Background())
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	var termSig atomic.Int64
	go func() {
		select {
		case sig := <-sigCh:
			if s, ok := sig.(syscall.Signal); ok {
				termSig.Store(int64(s))
			}
			cancel()
		case <-ctx.Done():
		}
	}()

	code := cli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	signal.Stop(sigCh)
	cancel()
	if s := termSig.Load(); s > 0 {
		os.Exit(128 + int(s))
	}
	os.Exit(code)
}
