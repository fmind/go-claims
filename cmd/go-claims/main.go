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
//	diff            Show semantic intent changes between committed claims/ and live tests, or two dirs
//	preview         Print rendered Markdown or JSON to stdout without writing to disk
//	schema          Print the embedded Draft 2020-12 JSON Schema v4
//	version         Print the go-claims version
//	help            Show this help message (supports help <command>)
//
// Report flags (generate, check, preview):
//
//	-dir string     output directory relative to repository root (default "claims")
//	-root string    repository root directory (defaults to cwd)
//	-source-lines   include #L line numbers in source links and JSON
//	-race           pass -race to go test (default false)
//	-timeout dur    abort after duration (e.g. 5m)
//	-stdin          read go test -json stream from stdin instead of invoking go test
//
// generate and check add -no-markdown (omit Markdown reports; JSON is always
// written), -draft (allow zero claims or all-todo suites), -json (emit
// machine-readable JSON summary and stderr error envelopes), and -test-json
// (stream raw go test -json events to stdout). diff adds -base, -head, -draft,
// and -json. version adds -json. preview adds -run and -format (markdown or json).
//
// Exit codes:
//
//	0  success
//	1  runtime failure or report drift
//	2  invalid usage or arguments
//	130  interrupted by SIGINT
//	143  terminated by SIGTERM
package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/fmind/go-claims/internal/cli"
)

var (
	errSIGINT  = errors.New("interrupted by SIGINT")
	errSIGTERM = errors.New("terminated by SIGTERM")
)

func signalContext() (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(context.Background())
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case sig := <-sigCh:
			// Restore default handling so a second signal terminates immediately.
			signal.Stop(sigCh)
			if sig == syscall.SIGTERM {
				cancel(errSIGTERM)
			} else {
				cancel(errSIGINT)
			}
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		signal.Stop(sigCh)
		cancel(nil)
	}
}

func main() {
	// Handle SIGPIPE in Go so broken stdout pipes return EPIPE without leaking SIG_IGN to children.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	ctx, stop := signalContext()
	code := cli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	cause := context.Cause(ctx)
	stop()
	if errors.Is(cause, errSIGTERM) {
		os.Exit(143)
	}
	if errors.Is(cause, errSIGINT) {
		os.Exit(130)
	}
	os.Exit(code)
}
