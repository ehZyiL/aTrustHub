package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

// 自动安装是在本进程退出之后才发生的：客户端只能知道「升级进程已经启动」，
// 不知道安装器有没有跑起来、装完没有。所以独立的升级进程必须把结果写回磁盘，
// 下次启动时读出来——否则失败就是彻底静默，用户只会看到应用莫名其妙关了。
//
// 这个文件跨平台：只有 Windows 会写结果文件，其他平台读不到就什么也不做。

const updateResultName = "connect-hub-update-result.json"

// updateAttemptResult 是升级进程留下的结果。字段名与 PowerShell 脚本一致。
type updateAttemptResult struct {
	OK       bool   `json:"ok"`
	Stage    string `json:"stage"`
	ExitCode *int   `json:"exitCode"`
	Message  string `json:"message"`
	Version  string `json:"version"`
	Artifact string `json:"artifact"`
}

// updateResultPath 放在系统临时目录：安装包已经在用户的「下载」文件夹里，
// 结果文件不进那里，免得给用户添一堆看不懂的中间文件。
func updateResultPath() string {
	return filepath.Join(os.TempDir(), updateResultName)
}

// readUpdateAttempt 读取上一次自动升级的结果。文件不存在属于正常情况。
func readUpdateAttempt(path string) (*updateAttemptResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, err
	}
	if len(data) > 16<<10 {
		return nil, errors.New("升级结果文件过大")
	}
	// Windows 的 Set-Content -Encoding UTF8 会带 BOM。
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var result updateAttemptResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func clearUpdateAttempt(path string) {
	_ = os.Remove(path)
}

// updateAttemptFailureText 把阶段码翻成用户能懂的一句话。
func updateAttemptFailureText(result *updateAttemptResult) string {
	version := strings.TrimPrefix(result.Version, "v")
	switch result.Stage {
	case "wait-timeout":
		return fmt.Sprintf("升级到 v%s 没有完成：应用退出超时，安装程序未启动。", version)
	case "installer-timeout":
		return fmt.Sprintf("升级到 v%s 没有完成：安装程序超时未结束。", version)
	case "installer-exit":
		return fmt.Sprintf("升级到 v%s 没有完成：安装程序没有正常退出（退出码 %s）。", version, exitCodeText(result.ExitCode))
	case "script-error":
		return fmt.Sprintf("升级到 v%s 没有完成：%s", version, firstLine(result.Message))
	default:
		return fmt.Sprintf("升级到 v%s 没有完成，请手动运行下载好的安装包。", version)
	}
}

func exitCodeText(code *int) string {
	if code == nil {
		return "未知"
	}
	return fmt.Sprintf("%d", *code)
}

// pendingFailureStillRelevant 判断上次的失败记录是否还值得提示：只有「尝试的
// 版本比当前运行版本新」才说明升级真的没成功。
func pendingFailureStillRelevant(result *updateAttemptResult, running string) bool {
	return versionGreater(result.Version, running)
}

// reportPendingUpdateResult 在启动时检查上一次自动升级的结果。成功就只记一行日志；
// 失败则把用户带到安装包所在目录，并说明该怎么手动完成。
func (a *app) reportPendingUpdateResult() {
	path := updateResultPath()
	result, err := readUpdateAttempt(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			a.noteUpdate("读取上次升级结果失败：" + err.Error())
		}
		return
	}
	clearUpdateAttempt(path)
	if result.OK {
		a.noteUpdate("上次自动升级已完成：v" + strings.TrimPrefix(result.Version, "v"))
		return
	}
	// 用户可能已经被脚本提醒着手动装上了（甚至装得更新）。此时再说「升级没完成」
	// 只会让人以为又坏了，所以只在「尝试的版本比当前运行版本新」时才报。
	if !pendingFailureStillRelevant(result, appBuild) {
		a.noteUpdate("上次升级失败记录已不适用（当前 v" + appBuild + "），忽略")
		return
	}
	message := updateAttemptFailureText(result)
	a.noteUpdate(message)
	if a.win != nil {
		a.win.Update(func() { a.toast = message })
	}
	if result.Artifact != "" {
		mygo.Shell.ShowItemInFolder(result.Artifact)
	}
}
