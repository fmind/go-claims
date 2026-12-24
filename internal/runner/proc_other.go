//go:build !unix && !windows

package runner

import "os/exec"

func configureProcessTree(*exec.Cmd) {}
