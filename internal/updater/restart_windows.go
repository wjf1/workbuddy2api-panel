//go:build windows

// restart_windows.go Windows 进程自替换后的重启实现。
//
// Windows 语义：当前 exe 已被改名成 .bak，磁盘上的原名文件是新版。
// 用 CreateProcess 以「与父进程脱钩」的方式拉起新进程（本进程退出后新进程
// 不被回收——cmd /c start 是最稳的脱钩方式，不依赖 STARTUPINFO 句柄继承）。
// 计划任务托管的部署（wb2api）由任务定义「失败后重启」兜底：本进程退出后
// 任务管理器会在 PT1M 内按策略拉起——所以这里优先尝试直接拉起，失败也不致命，
// 让上层只记日志（客户端拿到 200 后下次连就是新版）。
package updater

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func restartSelfImpl(exePath string) error {
	// 先起新进程（脱钩），短暂等待端口监听成功信号后退出自己。
	// cmd /c start "" <exe> 的参数引号：start 把第一个引号串当窗口标题，
	// 所以第一个 "" 是空标题、第二个才是可执行路径。
	cmd := exec.Command("cmd", "/c", "start", "", exePath)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000010 /* CREATE_NEW_CONSOLE */ | 0x00000200 /* CREATE_NEW_PROCESS_GROUP */}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("拉起新版本进程失败: %w", err)
	}
	// 不等新进程退出（它就是下一个服务实例）。给新进程一点绑定端口的时间，
	// 再让当前进程退出——太短可能出现「旧退新未起」的毫秒级空窗，计划任务
	// 的崩溃重启（PT1M）是这个空窗的最后兜底。
	go func() {
		time.Sleep(1500 * time.Millisecond)
		os.Exit(0)
	}()
	return nil
}
