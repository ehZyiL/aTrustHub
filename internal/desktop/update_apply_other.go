//go:build !windows

package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
)

// macOS 的 .app 目前是 ad-hoc 签名、未公证，静默替换会让 Gatekeeper 拦住
// 新版；Linux 的系统助手在 /usr/local/libexec，换掉需要 root。两个平台都走
// 「下载 + 打开安装包」，由用户完成最后一步。
func updateAutoInstall() bool { return false }

func applyUpdate(string, string) error { return errUpdateManualOnly }

// manualInstallStep 按安装包形态给出下一步。macOS 打开 dmg 会直接挂载；
// Linux 打开 tar.gz 是归档管理器，覆盖原目录后如果系统助手也换了，
// 还需要以 root 重跑一次安装脚本。
func manualInstallStep(path string, info *updateInfo) string {
	opened := mygo.Shell.OpenPath(path) == nil
	switch {
	case runtime.GOOS == "darwin":
		if opened {
			return fmt.Sprintf("已打开 v%s 的磁盘映像，请把 Connect Hub 拖到「应用程序」覆盖旧版本。", info.Version)
		}
		return fmt.Sprintf("已下载 v%s 到 %s，请手动打开并覆盖旧版本。", info.Version, filepath.Dir(path))
	case info.Format == "tar.gz" || info.Format == "zip":
		if opened {
			return fmt.Sprintf("已打开 v%s 安装包，请解压覆盖原目录；如果包里带了新的系统助手，再执行一次 install-capture-helper.sh。", info.Version)
		}
		return fmt.Sprintf("已下载 v%s 到 %s，请解压覆盖原目录。", info.Version, filepath.Dir(path))
	default:
		if _, err := os.Stat(path); err == nil {
			if startErr := exec.Command(path).Start(); startErr == nil {
				return fmt.Sprintf("正在启动 v%s 安装程序，请按提示完成安装。", info.Version)
			}
		}
		return fmt.Sprintf("已下载 v%s 到 %s，请手动运行。", info.Version, filepath.Dir(path))
	}
}
