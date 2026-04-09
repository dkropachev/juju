//go:build windows

package shell

import "os/exec"

func configureCommandProcessGroup(cmd *exec.Cmd) {}

func terminateCommandProcessGroup(cmd *exec.Cmd) {}
