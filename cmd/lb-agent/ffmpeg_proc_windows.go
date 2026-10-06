//go:build windows

package main

import "os/exec"

func configureFFmpegCmd(cmd *exec.Cmd) {}

func killFFmpegCmd(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
