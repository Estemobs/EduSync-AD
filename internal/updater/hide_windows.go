package updater

import (
	"os/exec"
	"syscall"
)

// createNoWindow is the Windows process flag CREATE_NO_WINDOW.
const createNoWindow = 0x08000000

// hideConsole keeps cmd.exe from opening a console that the user could close
// in the middle of the installation.
func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
