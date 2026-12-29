//go:build !unix

package main

import "os/exec"

func configureProcessTree(_ *exec.Cmd) {}
