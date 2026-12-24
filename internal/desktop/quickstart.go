package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
)

// quickstartPaths 列出使用说明可能的位置。安装版放在安装目录，macOS 打包在
// .app 的 Resources 里，便携版就是可执行文件旁边；开发时再兜一下仓库里的 docs。
func quickstartPaths(exeDir, resourcesDir string) []string {
	var paths []string
	if exeDir != "" {
		paths = append(paths, filepath.Join(exeDir, "README.md"))
	}
	if resourcesDir != "" {
		paths = append(paths, filepath.Join(resourcesDir, "README.md"))
	}
	if exeDir != "" {
		paths = append(paths,
			filepath.Join(exeDir, "..", "Resources", "README.md"),
			filepath.Join(exeDir, "docs", "QUICKSTART.md"),
		)
	}
	for _, name := range []string{"WINDOWS-QUICKSTART.md", "MACOS-QUICKSTART.md", "LINUX-QUICKSTART.md"} {
		paths = append(paths, filepath.Join("docs", name))
	}
	return paths
}

// firstExisting 返回第一个存在的文件；都不存在时返回空。
func firstExisting(paths []string) string {
	for _, path := range paths {
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return path
		}
	}
	return ""
}

// quickstartDocsURL 返回构建配置里声明的产品使用说明地址。多产品化之后同一个
// 客户端骨架可以装成不同软件，说明文档由授权服务器按产品下发，不必改代码。
func (a *app) quickstartDocsURL() string {
	if a.desktopAuth == nil {
		return ""
	}
	return a.desktopAuth.config.DocsURL
}

// openQuickstart 打开使用说明：产品声明了在线地址就用它，否则用随包 README。
// 两条路都不通时提示去项目主页，而不是让按钮点下去没反应。
func (a *app) openQuickstart() {
	if url := a.quickstartDocsURL(); url != "" {
		if err := mygo.Shell.OpenExternal(url); err == nil {
			return
		} else {
			a.toast = "打不开使用说明：" + err.Error()
			return
		}
	}
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	resources, _ := mygo.App.Path(mygo.PathResources)
	path := firstExisting(quickstartPaths(exeDir, resources))
	if path == "" {
		a.toast = "安装目录里没有找到使用说明，可以到项目主页查看。"
		return
	}
	if err := openDocFile(path); err != nil {
		a.toast = "打不开使用说明：" + err.Error()
	}
}

// openLicenseNotice 打开随包或仓库中的项目许可证；找不到时说明可能的查看位置。
func (a *app) openLicenseNotice() {
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	resources, _ := mygo.App.Path(mygo.PathResources)
	var paths []string
	if exeDir != "" {
		paths = append(paths,
			filepath.Join(exeDir, "LICENSE"),
			filepath.Join(exeDir, "LICENSES", "aTrustHub-AGPL-3.0.txt"),
			filepath.Join(exeDir, "..", "Resources", "LICENSE"),
			filepath.Join(exeDir, "..", "Resources", "LICENSES", "aTrustHub-AGPL-3.0.txt"),
			filepath.Join(exeDir, "..", "..", "..", "LICENSES", "aTrustHub-AGPL-3.0.txt"),
		)
	}
	if resources != "" {
		paths = append(paths,
			filepath.Join(resources, "LICENSE"),
			filepath.Join(resources, "LICENSES", "aTrustHub-AGPL-3.0.txt"),
		)
	}
	paths = append(paths, "LICENSE")
	path := firstExisting(paths)
	if path == "" {
		a.toast = "未找到随包许可证，请查看安装目录的 LICENSES 或项目仓库中的 LICENSE。"
		return
	}
	if err := openDocFile(path); err != nil {
		a.toast = "打不开许可证：" + err.Error()
	}
}

// openDocFile 用平台默认方式打开说明文档。Windows 上 .md 没有关联程序时
// ShellExecute 会弹「选择一个应用」，所以固定用记事本。
func openDocFile(path string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("notepad.exe", path).Start()
	case "darwin":
		return exec.Command("open", path).Start()
	default:
		return exec.Command("xdg-open", path).Start()
	}
}
