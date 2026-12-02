//go:build !windows

// restart_unix.go 非 Windows 平台的重启实现（直接 exec 同路径新进程）。
package updater

import (
	"fmt"
	"os"
	"os/exec"
	"time"
)

func restartSelfImpl(exePath string) error {
	cmd := exec.Command(exePath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("拉起新版本进程失败: %w", err)
	}
	go func() {
		time.Sleep(1500 * time.Millisecond)
		os.Exit(0)
	}()
	return nil
}
