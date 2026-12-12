package desktop

import (
	"fmt"
	"os"
	"strings"
)

// 这段脚本内容与平台无关（纯字符串生成），放在不带构建标签的文件里：
// 这样在 Linux/macOS 上也能测试编码、引号转义与阶段码，而不是只能等 Windows 实机。
// 真正会执行它的只有 update_apply_windows.go。

// windowsScriptBytes 返回带 UTF-8 BOM 的脚本字节。这一步不能省：Windows
// PowerShell 5.1 执行 -File 时不带 BOM 的 .ps1 会按本地 ANSI 码页解码，
// 中文 Windows 上是 CP936。脚本里写着安装包与结果文件的绝对路径
// （C:\Users\张三\...），按 CP936 读就变成乱码路径，安装器找不到、结果文件
// 写不到客户端约定的位置，而那时主应用已经退出了。
func windowsScriptBytes(script string) []byte {
	return append([]byte{0xef, 0xbb, 0xbf}, []byte(script)...)
}

// updateScript 生成独立升级进程的 PowerShell 脚本。
//
// 两个职责：一是把安装结果写回结果文件，二是失败时主动把安装包交到用户手里。
// 后者不能只依赖「下次启动应用时提示」——应用已经被关掉了，用户不解压、
// 不重开就永远看不到那句提示。
func updateScript(installer, version string) string {
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$result = [ordered]@{ ok = $false; stage = 'start'; exitCode = $null; message = ''; version = %s; artifact = %s }
try {
    $target = Get-Process -Id %d -ErrorAction SilentlyContinue
    if ($target) {
        try { $target.WaitForExit(300000) | Out-Null } catch { }
        if (-not $target.HasExited) {
            $result.stage = 'wait-timeout'
            throw '应用未在 5 分钟内退出'
        }
    }
    $result.stage = 'installer'
    $installer = Start-Process -FilePath %s -ArgumentList '/S' -PassThru -WindowStyle Hidden
    if (-not $installer.WaitForExit(600000)) {
        $result.stage = 'installer-timeout'
        throw '安装程序超时未结束'
    }
    $result.exitCode = $installer.ExitCode
    if ($installer.ExitCode -eq 0) {
        $result.stage = 'done'
        $result.ok = $true
    } else {
        $result.stage = 'installer-exit'
        $result.message = "安装程序退出码 $($installer.ExitCode)"
    }
} catch {
    if (-not $result.message) { $result.message = "$_" }
    if ($result.stage -eq 'start') { $result.stage = 'script-error' }
}
$result | ConvertTo-Json | Set-Content -Path %s -Encoding UTF8
if (-not $result.ok) {
    # 先立在文件管理器里把安装包选中：即使弹窗失败，用户也能看到东西。
    try {
        $explorerArgs = '/select,"' + $result.artifact + '"'
        Start-Process -FilePath 'explorer.exe' -ArgumentList $explorerArgs
    } catch { }
    try {
        Add-Type -AssemblyName System.Windows.Forms
        $dialog = "升级到 v" + $result.version + " 没有完成：" + $result.message + "。" + [Environment]::NewLine + [Environment]::NewLine + "安装包已保留，请先退出 Connect Hub，再手动运行它。"
        [System.Windows.Forms.MessageBox]::Show($dialog, 'Connect Hub 升级未完成') | Out-Null
    } catch { }
}
`, psQuote(version), psQuote(installer), os.Getpid(), psQuote(installer), psQuote(updateResultPath()))
}

// psQuote 把值包成 PowerShell 单引号字面量（内部单引号写成两个）。
// %TEMP% 里带撇号的情况（用户名叫 O'Brien）不转义会让整段脚本解析失败，
// 而脚本跑不起来的后果是连结果文件都没人写，失败就变成彻底静默。
func psQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
