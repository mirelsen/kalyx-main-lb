//go:build !windows

package api

import "os/exec"

func hideConsole(cmd *exec.Cmd) {}
