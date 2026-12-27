//go:build windows

package updater

import "fmt"

func syscallExec(_ string, _ []string) error {
	return fmt.Errorf("Windows 下请通过 Restart() 拉起新进程后退出当前进程")
}
