//go:build windows

package runner

import (
	"context"
	"os/exec"
	"strconv"
	"time"
)

func configureProcessTree(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		killCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := exec.CommandContext(killCtx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run(); err == nil { //nolint:gosec // terminates the child go test process tree by numeric PID on Windows
			return nil
		}
		return cmd.Process.Kill()
	}
}
