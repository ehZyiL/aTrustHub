//go:build windows

package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/egoist/mygo"
)

// Windows 能静默升级，但只有「安装版」可以：NSIS 的默认安装目录是
// %LOCALAPPDATA%\Programs\ConnectHub，从别处（比如解压出来的便携目录）启动的
// 客户端如果也走自动安装，安装器会把新版写进默认目录，原来的便携目录仍是旧版，
// 用户下次从原入口启动又会收到升级提示。
func updateAutoInstall() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return false
	}
	installed := filepath.Join(local, "Programs", "ConnectHub")
	// Windows 路径大小写不敏感；Clean 掉末尾分隔符与冗余的 . 。
	return strings.EqualFold(filepath.Clean(filepath.Dir(exe)), filepath.Clean(installed))
}

// applyUpdate 起一个独立的 PowerShell 脚本，等本进程退出后再静默运行安装包，
// 并把安装结果写回结果文件（见 update_result.go）。
//
// 之所以要等：安装器要覆盖正在运行的 connect-hub.exe，而 Windows 不允许删除
// 正在执行的映像。用 WaitForExit 而不是固定 sleep，是因为退出还要依次停掉隧道、
// 助手与系统代理，耗时不可预测；超时就放弃安装并留下结果，绝不硬装。
func applyUpdate(path, version string) error {
	script := updateScript(path, version)
	// 脚本自己住临时目录，安装包留在用户的「下载」文件夹里。
	dir, err := os.MkdirTemp("", "connect-hub-update-")
	if err != nil {
		return err
	}
	scriptPath := filepath.Join(dir, "connect-hub-update.ps1")
	// 必须带 BOM：PowerShell 5.1 读无 BOM 的 .ps1 会用本地 ANSI 码页，
	// 中文用户名下的路径会变成乱码。
	if err := os.WriteFile(scriptPath, windowsScriptBytes(script), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	// 走 systemPath：PATH 里没有 System32 的机器上，光写 powershell.exe 会
	// 直接找不到。
	command := exec.Command(systemPath("powershell.exe"), "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-WindowStyle", "Hidden", "-File", scriptPath)
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNewProcessGroup | createNoWindow,
	}
	if err := command.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	// 脚本第一件事是写就绪标记。拿不到标记就说明 PowerShell 根本没执行脚本，
	// 此时必须报错让上层回退到手动安装：一旦就这样退出应用，用户看到的就是
	// 「下载完自己关了」，安装器一次都没跑。
	if err := waitForUpdateScript(dir, updateScriptTimeout); err != nil {
		_ = command.Process.Kill()
		_ = command.Process.Release()
		return err
	}
	// 释放句柄：父进程马上要退出，不能还持有子进程的句柄等它结束。
	return command.Process.Release()
}

// manualInstallStep 只定位文件，不直接运行安装包：本应用还在占用
// connect-hub.exe，此时启动 NSIS 只会得到「无法写入」。
func manualInstallStep(path string, info *updateInfo) string {
	mygo.Shell.ShowItemInFolder(path)
	return fmt.Sprintf("已下载 v%s 安装包。请先退出本应用，再运行它完成升级。", info.Version)
}

const (
	createNewProcessGroup = 0x00000200
	// CREATE_NO_WINDOW，不是 DETACHED_PROCESS：后者让 powershell.exe 5.1
	// 拿不到控制台，脚本还没解析就以退出码 0 静默退出，安装器一次都不会运行。
	createNoWindow = 0x08000000
	// updateScriptTimeout 是等就绪标记的上限：PowerShell 5.1 冷启动偶尔要几秒。
	updateScriptTimeout = 10 * time.Second
)
