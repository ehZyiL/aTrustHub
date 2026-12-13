//go:build linux

package desktop

import (
	"github.com/ehzyil/connect-hub/internal/capture"
	"github.com/ehzyil/connect-hub/internal/license"
)

// wireCaptureLicense 把「构建带不带许可」与「这次运行拿没拿到许可」交给 capture
// 包。自动恢复与助手安装检查都是从 context.Background() 起的探针，它们拿不到
// 桌面层的 ctx；不从这里兜底，正式包也会被判成开发构建，进而把自动恢复永久暂停。
func (a *app) wireCaptureLicense() {
	capture.SetBuildLicense(desktopLicenseBuild != "")
	capture.SetLicenseRunProvider(func() *license.DesktopRun {
		if a.desktopAuth == nil || !a.desktopBusinessAllowed() {
			return nil
		}
		return a.desktopAuth.live.Load()
	})
}
