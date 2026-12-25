//go:build !unix && !windows

package runner

import "os/exec"

// ConfigureProcessTree is a no-op on platforms without Unix process groups or Windows taskkill.
func ConfigureProcessTree(*exec.Cmd) {}
