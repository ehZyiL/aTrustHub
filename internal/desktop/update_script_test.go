package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPSQuote(t *testing.T) {
	cases := map[string]string{
		`C:\Temp\setup.exe`:      `'C:\Temp\setup.exe'`,
		`C:\Users\O'Brien\a.exe`: `'C:\Users\O''Brien\a.exe'`,
		`plain`:                  `'plain'`,
		`two'quotes'here`:        `'two''quotes''here'`,
		`1.0.0-beta.1`:           `'1.0.0-beta.1'`,
	}
	for input, want := range cases {
		if got := psQuote(input); got != want {
			t.Errorf("psQuote(%q)=%q want %q", input, got, want)
		}
	}
}

// 脚本文件必须带 BOM：PowerShell 5.1 对无 BOM 的 .ps1 按本地 ANSI 码页解码，
// 中文用户名（C:\Users\张三\…）会变成乱码路径，安装器找不到、结果文件写不回
// 约定位置，而那时主应用已经退出。
func TestWindowsScriptBytesCarryUTF8BOM(t *testing.T) {
	script := updateScript(`C:\Users\张三\AppData\Local\Temp\connect-hub-update-1\setup.exe`, "0.4.0")
	data := windowsScriptBytes(script)
	if len(data) < 3 || data[0] != 0xef || data[1] != 0xbb || data[2] != 0xbf {
		t.Fatalf("脚本文件缺少 UTF-8 BOM：% x", data)
	}
	// 去掉 BOM 后必须是合法 UTF-8，且中文路径原样保留。
	body := string(data[3:])
	if !utf8.ValidString(body) {
		t.Fatal("脚本内容不是合法 UTF-8")
	}
	if !strings.Contains(body, `C:\Users\张三`) {
		t.Fatalf("中文路径被改写了：%s", body)
	}
}

// 安装器启动后失败时，独立脚本必须自己把安装包交给用户：那时客户端已经退出，
// 「下次启动再提示」等于用户什么也看不到。
func TestUpdateScriptDeliversInstallerOnFailure(t *testing.T) {
	script := updateScript(`C:\Temp\setup.exe`, "0.4.0")
	for _, want := range []string{
		"if (-not $result.ok) {",
		"explorer.exe",
		`/select,"`,
		"System.Windows.Forms.MessageBox",
		"请先退出 Connect Hub，再手动运行它",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("脚本里缺少失败交付逻辑：%q", want)
		}
	}
}

// 脚本要在用户目录带撇号时也能被 PowerShell 正常解析：解析失败等于连结果文件
// 都没人写，失败就彻底静默了。
func TestUpdateScriptQuotesPathsAndReportsStages(t *testing.T) {
	installer := `C:\Users\O'Brien\AppData\Local\Temp\connect-hub-update-1\connect-hub-setup-windows-amd64.exe`
	script := updateScript(installer, "0.4.0")

	if strings.Contains(script, `-FilePath 'C:\Users\O'Brien`) {
		t.Fatal("安装包路径里的撇号没有转义")
	}
	if !strings.Contains(script, `O''Brien`) {
		t.Fatalf("撇号应被写成两个：%s", script)
	}
	for _, want := range []string{
		"WaitForExit(300000)", // 等应用退出，超时就不装
		"wait-timeout",
		"installer-timeout",
		"installer-exit",
		"script-error",
		"WaitForExit(600000)",
		"-ArgumentList '/S'",
		// 第一件事是写就绪标记：客户端等到它才确认脚本真跑了。
		updateReadyName,
		// 装好之后把安装包从「下载」文件夹里删掉。
		"Remove-Item -LiteralPath $result.artifact",
		psQuote(updateResultPath()),
		fmt.Sprintf("-Id %d", os.Getpid()),
	} {
		if !strings.Contains(script, want) {
			t.Errorf("脚本里缺少 %q", want)
		}
	}
	// 版本号也会写进结果文件，同样不能被当成 PowerShell 代码。
	if !strings.Contains(script, psQuote("0.4.0")) {
		t.Errorf("版本号没有按字面量引用")
	}
}

// 静态断言只能检查脚本里有没有那几段字符串，查不出引号/括号不平衡这类语法错误。
// 装了 PowerShell 的机器上（Windows 开发机、Windows CI）直接让 PowerShell 自己
// 解析一遍：语法错误在发布前暴露，而不是等用户点升级时才发现脚本根本跑不起来。
func TestUpdateScriptParsesInPowerShell(t *testing.T) {
	shell := ""
	for _, candidate := range []string{"powershell.exe", "pwsh", "powershell"} {
		if path, err := exec.LookPath(candidate); err == nil {
			shell = path
			break
		}
	}
	if shell == "" {
		t.Skip("本机没有 PowerShell，无法解析脚本；这一步在 Windows 上才有意义")
	}

	scriptPath := filepath.Join(t.TempDir(), "connect-hub-update.ps1")
	script := updateScript(`C:\Users\张三\AppData\Local\Temp\x\setup.exe`, "0.4.0")
	if err := os.WriteFile(scriptPath, windowsScriptBytes(script), 0o600); err != nil {
		t.Fatal(err)
	}

	const check = `$errors = $null
[void][System.Management.Automation.Language.Parser]::ParseFile($env:CH_UPDATE_SCRIPT, [ref]$null, [ref]$errors)
if ($errors -and $errors.Count -gt 0) { $errors | ForEach-Object { Write-Output $_.Message }; exit 1 }`
	command := exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", check)
	command.Env = append(os.Environ(), "CH_UPDATE_SCRIPT="+scriptPath)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("PowerShell 解析脚本失败：%v\n%s", err, output)
	}
}
