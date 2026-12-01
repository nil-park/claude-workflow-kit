//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

const windowsDetachedProcess = 0x00000008

func configureDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windowsDetachedProcess | syscall.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
}
