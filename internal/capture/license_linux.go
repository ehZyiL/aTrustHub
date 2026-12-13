//go:build linux

package capture

import (
	"context"
	"sync"

	"github.com/ehzyil/connect-hub/internal/license"
)

// 许可状态有两个独立来源，混起来就会误判：
//
//   - 「构建时带不带许可」是**编译期属性**（desktopLicenseBuild 是否为空），
//     它决定程序与助手的组合对不对得上。
//   - 「这次运行有没有拿到许可」是**运行期状态**（登录授权之后才有）。
//
// 只从 ctx 里取运行许可会漏掉一整类调用：自动恢复与助手安装检查都是从
// context.Background() 起的短命探针，它们拿不到桌面层的 ctx。于是正式包的
// 用户每次都会被判成「开发构建」，而这条错误在 auto_capture 里又是「配置错误、
// 重试无用、直接暂停」——自动恢复就再也不会启动。
var licenseState struct {
	mu      sync.RWMutex
	build   bool
	current func() *license.DesktopRun
}

// SetBuildLicense 由桌面层在启动时写入：当前程序是否在构建时嵌入了运行许可。
func SetBuildLicense(has bool) {
	licenseState.mu.Lock()
	licenseState.build = has
	licenseState.mu.Unlock()
}

// SetLicenseRunProvider 注入「当前生效的运行许可」，未生效时返回 nil。
// 探针的 ctx 里没有许可时用它兜底，传 nil 表示不再兜底。
func SetLicenseRunProvider(fn func() *license.DesktopRun) {
	licenseState.mu.Lock()
	licenseState.current = fn
	licenseState.mu.Unlock()
}

// buildHasLicense 报告当前程序的构建是否带运行许可。
func buildHasLicense() bool {
	licenseState.mu.RLock()
	defer licenseState.mu.RUnlock()
	return licenseState.build
}

// currentRun 先看 ctx（显式传入的优先），再看桌面层注入的提供者。
func currentRun(ctx context.Context) *license.DesktopRun {
	if run := license.ComponentRun(ctx); run != nil {
		return run
	}
	licenseState.mu.RLock()
	provider := licenseState.current
	licenseState.mu.RUnlock()
	if provider == nil {
		return nil
	}
	return provider()
}
