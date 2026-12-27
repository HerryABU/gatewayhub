//go:build !windows

package updater

import "syscall"

func syscallExec(exe string, args []string) error {
	return syscall.Exec(exe, args, nil)
}
