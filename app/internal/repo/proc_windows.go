//go:build windows

package repo

import (
	"os/exec"
	"syscall"
)

// createNoWindow stops each git process from opening its own console window
// (the app is a GUI program, so Windows would otherwise create one per call).
const createNoWindow = 0x08000000

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
