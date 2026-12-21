// Command go-claims runs Go black-box acceptance tests and emits deterministic,
// redacted Markdown and JSON living specifications.
//
// Usage:
//
//	go tool go-claims <command> [flags] [packages...] [-- <go test flags>]
//
// Commands:
//
//	generate (gen)  Run go test and write deterministic claims/ reports
//	check           Verify committed claims/ reports match test execution
//	preview         Print rendered Markdown to stdout without writing disk
//	schema          Print the embedded Draft 2020-12 JSON Schema v1
//	version         Print the go-claims version
//	help            Show this help message
//
// Common flags:
//
//	-dir string     output directory relative to repository root (default "claims")
//	-root string    repository root directory (defaults to cwd)
//	-source-lines   include #L line numbers in source links and JSON
//	-race           pass -race to go test
//	-stdin          read go test -json stream from stdin instead of invoking go test
//
// generate and check add -formats (default "json,markdown"), -draft (allow
// zero claims or all-todo suites), and -test-json (stream raw go test -json
// events to stdout). preview adds -run.
//
// Exit codes:
//
//	0  success
//	1  runtime failure or report drift
//	2  invalid usage or arguments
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
