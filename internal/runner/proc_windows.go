//go:build windows

package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"time"
)

// ConfigureProcessTree terminates the child process tree via taskkill on cancellation on Windows.
func ConfigureProcessTree(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		killCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := exec.CommandContext(killCtx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run(); err == nil { //nolint:gosec // terminates the child go test process tree by numeric PID on Windows
			return nil
		}
		err := cmd.Process.Kill()
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, os.ErrInvalid) {
			return os.ErrProcessDone
		}
		return err
	}
}
