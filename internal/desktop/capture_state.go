package desktop

// captureRuntimeKind 是接管生命周期在界面上的统一语义：真实占用、切换中、
// 部分生效、失败与关闭过程必须分开，不能再用「占用中」冒充「已生效」。
type captureRuntimeKind int

const (
	captureRuntimeOff captureRuntimeKind = iota
	captureRuntimeActive
	captureRuntimeSwitching
	captureRuntimePartial
	captureRuntimeFailed
	captureRuntimeCleanupFailed
	captureRuntimeClosing
)

// captureRuntime 是一帧里接管方式与运行时状态的唯一展示来源。Mode 是界面
// 档位文案，Kind 决定颜色/语义，Suffix 给芯片，Label 给简单模式状态行。
type captureRuntime struct {
	Mode   string
	Kind   captureRuntimeKind
	Suffix string
	Label  string
	Error  string
}

// appCaptureState 把应用接管控制器的真实生命周期翻成统一展示状态。Busy 与
// CleanupPending 表示控制器仍占用，不是成功；Running 同时带错误是部分生效；
// 清理失败必须单独呈现，不能落回笼统的「未生效」。
func appCaptureState(status resourceTUNStatus) captureRuntime {
	rt := captureRuntime{Mode: captureAppCapture}
	switch {
	case status.Busy:
		rt.Kind = captureRuntimeSwitching
		rt.Suffix = "切换中…"
		rt.Label = "应用接管处理中…"
	case status.CleanupPending && status.Error != "":
		rt.Kind = captureRuntimeCleanupFailed
		rt.Suffix = "清理未完成"
		rt.Label = "应用接管清理未完成"
		rt.Error = status.Error
	case status.CleanupPending:
		rt.Kind = captureRuntimeSwitching
		rt.Suffix = "切换中…"
		rt.Label = "应用接管正在停止…"
	case status.Running && status.Error != "":
		rt.Kind = captureRuntimePartial
		rt.Suffix = "部分生效"
		rt.Label = "应用接管部分生效"
		rt.Error = status.Error
	case status.Running:
		rt.Kind = captureRuntimeActive
		rt.Suffix = "已生效"
		rt.Label = "应用接管生效中"
	default:
		rt.Kind = captureRuntimeFailed
		rt.Suffix = "未生效"
		rt.Label = "应用接管未生效"
		rt.Error = status.Error
	}
	return rt
}

// captureRuntimeState 汇总芯片、简单模式与设置页共用的接管生命周期。
// 用户选「不使用」后，异步停止/清理还没结束前仍显示关闭过程，而不是立刻
// 宣称已经「不使用」。
func (a *app) captureRuntimeState() captureRuntime {
	pendingMode := a.captureSwitchPending()
	mode := a.captureMode()
	appStatus := resourceTUNStatus{}
	if a.resourceTUN != nil {
		appStatus = a.resourceTUN.View()
	}
	tunOn := a.tunOn.Load()
	tunPending := a.tunPending.Load()
	sysProxyOn := a.sysProxyOn.Load()

	if pendingMode == captureOff &&
		(appStatus.Running || appStatus.Busy || appStatus.CleanupPending || tunOn || tunPending || sysProxyOn) {
		if appStatus.CleanupPending && appStatus.Error != "" {
			return captureRuntime{
				Mode:   captureOff,
				Kind:   captureRuntimeCleanupFailed,
				Suffix: "清理未完成",
				Label:  "接管清理未完成",
				Error:  appStatus.Error,
			}
		}
		return captureRuntime{
			Mode:   captureOff,
			Kind:   captureRuntimeClosing,
			Suffix: "正在关闭",
			Label:  "接管正在关闭…",
		}
	}

	if pendingMode != "" && pendingMode != captureOff {
		return captureRuntime{
			Mode:   pendingMode,
			Kind:   captureRuntimeSwitching,
			Suffix: "切换中…",
			Label:  pendingMode + "切换中…",
		}
	}

	switch mode {
	case captureAppCapture:
		return appCaptureState(appStatus)
	case captureGlobalTUN:
		if tunPending {
			return captureRuntime{
				Mode:   captureGlobalTUN,
				Kind:   captureRuntimeSwitching,
				Suffix: "切换中…",
				Label:  "全局 TUN 切换中…",
			}
		}
		ready, _ := a.captureReady(captureGlobalTUN)
		if tunOn && ready {
			return captureRuntime{
				Mode:   captureGlobalTUN,
				Kind:   captureRuntimeActive,
				Suffix: "已生效",
				Label:  "全局 TUN 生效中",
			}
		}
		return captureRuntime{
			Mode:   captureGlobalTUN,
			Kind:   captureRuntimeFailed,
			Suffix: "未生效",
			Label:  "全局 TUN 未生效",
		}
	case captureSystem:
		ready, _ := a.captureReady(captureSystem)
		if sysProxyOn && ready {
			return captureRuntime{
				Mode:   captureSystem,
				Kind:   captureRuntimeActive,
				Suffix: "已生效",
				Label:  "系统代理生效中",
			}
		}
		return captureRuntime{
			Mode:   captureSystem,
			Kind:   captureRuntimeFailed,
			Suffix: "未生效",
			Label:  "系统代理未生效",
		}
	}
	return captureRuntime{Mode: captureOff, Kind: captureRuntimeOff}
}
