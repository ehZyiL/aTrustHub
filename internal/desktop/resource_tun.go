package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/dnsmapping"
	"github.com/ehzyil/connect-hub/internal/localapps"
	"github.com/ehzyil/connect-hub/internal/localapps/takeover"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

func (a *app) resourceTUNActive() bool {
	if a.resourceTUN == nil {
		return false
	}
	v := a.resourceTUN.View()
	return v.Running || v.Busy || v.CleanupPending
}

func (a *app) setupResourceTUN() {
	if !supportsResourceTUN() || a.resourceTUN != nil || a.local == nil {
		return
	}
	var notifyMu sync.Mutex
	lastMessage := ""
	a.resourceTUN = &takeover.Controller{Configs: a.resourceCaptureConfigs,
		StartCapture: func(ctx context.Context, configs []localapps.CaptureConfig) (localapps.SystemCapture, error) {
			ctx, err := a.desktopComponentContext(ctx)
			if err != nil {
				return nil, err
			}
			return a.local.StartSystemCapture(ctx, configs, func(ctx context.Context, network, address string) (net.Conn, error) {
				if network == "udp4" {
					return a.mgr.DialCapturedUDP(ctx, address)
				}
				return a.mgr.DialCaptured(ctx, network, address)
			})
		},
		SuspendProxy: func() (func() error, error) {
			_, port, err := net.SplitHostPort(a.mgr.Aggregate().Addr)
			if err != nil {
				port = "0"
			}
			return suspendProxyForResourceTUN(a.dir, net.JoinHostPort("127.0.0.1", port), func(message string) {
				a.tunLogf("%s", message)
			})
		}, Changed: func() {
			view := a.resourceTUN.View()
			message := view.Error
			if message == "" && view.Running {
				message = "应用接管（系统 TUN）已就绪：IPv4 TCP + DNS，复用在线 VPN 会话"
			}
			if message == "" && !view.Busy {
				message = "应用接管（系统 TUN）已停止"
			}
			notifyMu.Lock()
			changed := message != "" && message != lastMessage
			lastMessage = message
			notifyMu.Unlock()
			if changed {
				a.tunLogf("%s", message)
			}
			if changed && view.Error != "" {
				// 启动或接管失败要主动告知，不能只躺在设置页的状态行里。
				a.setToast(view.Error)
			}
			// 自动恢复状态机先记录结果；它返回 true 时说明这次结果是自动
			// 恢复流程在负责，失败不能把记住的 CaptureMode 改写成「不使用」。
			autoHandled := a.noteAutoCaptureResult(view)
			// 接管真的跑起来才记住；失败时不留假的目标，记成「不使用」。
			switch {
			case view.Running:
				a.rememberCaptureMode(captureAppCapture)
			case view.Busy || view.CleanupPending:
				// 还在切换或清理：等下一次通知再说。
			case view.Error != "" && !autoHandled:
				a.rememberCaptureMode(captureOff)
			}
			// 控制器每 2 秒会通知一次：走合并入口，隐藏时被门控拦住。
			a.invalidateCoalesced()
		}}
}

func (a *app) resourceCaptureConfigs() ([]localapps.CaptureConfig, error) {
	cfg := a.store.Config()
	var result []localapps.CaptureConfig
	// skipped 记录“这个网关本次不能接管”的原因。一个网关不可用（旧核心、会话已结束、
	// 资源解析失败）不能让其余网关一起放弃；全部不可用时才返回真的错误。
	var skipped []string
	online := 0
	for _, gateway := range a.mgr.ResourceGateways() {
		if gateway.Excluded {
			continue
		}
		point := cfg.Find(gateway.ID)
		if point == nil {
			continue
		}
		// "Logged in" and "capturable" are different failures. A LAN relay node
		// is a real pool gateway with a real session even though only its TCP/IP
		// resources can enter transparent capture; counting it only after the
		// capture-specific checks made a perfectly connected share look logged
		// out.
		if gateway.Online {
			online++
		}
		var connection vpn.AppConnection
		if gateway.Online {
			if !gateway.Strict {
				skipped = append(skipped, gateway.Name+" 不支持严格 VPN 拨号，需要更新配套核心")
				continue
			}
			var err error
			connection, err = a.mgr.LocalAppConnection(gateway.ID)
			if err != nil {
				skipped = append(skipped, gateway.Name+"："+err.Error())
				continue
			}
		} else {
			if gateway.Known == nil {
				continue
			}
			// Offline records install capture guards only. DNS and business
			// authorization still come from Manager, which rejects this owner.
			key := fmt.Sprintf("guard/%s/%d/%s", gateway.ID, gateway.Generation, gateway.Version)
			connection = vpn.AppConnection{Key: key, Identity: dnsmapping.Identity{Key: key, GatewayID: gateway.ID, Generation: gateway.Generation, Version: gateway.Version}, Resources: gateway.Known, Active: func() bool { return true }, SelectDNS: a.mgr.SelectMappedDNS,
				MappedDNS: func(context.Context, []byte, string) (workeripc.Message, error) {
					return workeripc.Message{}, net.ErrClosed
				},
				BeginPublication: func(string) (func(), error) { return nil, net.ErrClosed }, ConfirmAliases: func([]workeripc.DNSAlias) error { return net.ErrClosed }}
		}
		domains, err := localapps.DNSDomains(connection.Resources)
		if err != nil {
			skipped = append(skipped, gateway.Name+"："+err.Error())
			continue
		}
		networks, err := localapps.CaptureNetworks(connection.Resources)
		if err != nil {
			skipped = append(skipped, gateway.Name+"："+err.Error())
			continue
		}
		if len(domains) == 0 && len(networks) == 0 {
			continue
		}
		result = append(result, localapps.CaptureConfig{Key: connection.Key, Identity: connection.Identity, Guard: !gateway.Online, Gateway: point.Server, Domains: domains, Networks: networks,
			Exchange: connection.DNS, MappedDNS: connection.MappedDNS, SelectDNS: connection.SelectDNS, BeginPublication: connection.BeginPublication, CheckPublication: connection.CheckPublication, MappingPrefix: connection.MappingPrefix, ConfirmAliases: connection.ConfirmAliases,
			ReservedPools: connection.ReservedPools, AliasNetworks: connection.AliasNetworks, Active: connection.Active})
	}
	running := a.resourceTUN != nil && a.resourceTUN.View().Running
	if online == 0 && !running {
		return nil, errors.New("请先登录至少一个加入统一资源池的网关")
	}
	if len(result) == 0 {
		if len(skipped) > 0 {
			return nil, errors.New(strings.Join(skipped, "；"))
		}
		return nil, errors.New("没有可接管的网络资源")
	}
	if len(skipped) > 0 {
		// The controller starts the capture and shows the reason; it does not
		// treat the whole takeover as failed.
		return result, takeover.PartialError{Reasons: skipped}
	}
	return result, nil
}

type resourceTUNStatus = takeover.Status

func supportsResourceTUN() bool { return runtime.GOOS == "windows" || runtime.GOOS == "linux" }

func (a *app) stopAppCaptureByUser() {
	a.clearAutoRestoreAppCapture()
	if a.resourceTUN != nil {
		a.resourceTUN.Stop()
	}
	a.rememberCaptureMode(captureOff)
}

// captureStatus 是应用接管的状态行：下拉负责开关，这里只报状态与修正入口。
func (a *app) captureStatus(c *ui.Context) {
	if !supportsResourceTUN() {
		return
	}
	t := c.Theme()
	status := resourceTUNStatus{}
	if a.resourceTUN != nil {
		status = a.resourceTUN.View()
	}
	state := appCaptureState(status)
	switch {
	case state.Kind == captureRuntimeActive:
		ui.Text(c, "应用接管：已接管 IPv4 TCP + DNS（UDP 试验）").
			FontSize(fontSizeBody).TextColor(t.Success)
	case state.Kind == captureRuntimePartial:
		ui.Text(c, "应用接管：部分生效，需检查").FontSize(fontSizeBody).TextColor(t.Danger).
			Tooltip(state.Error)
	case state.Kind == captureRuntimeSwitching && status.Busy:
		ui.Text(c, "应用接管：处理中…").FontSize(fontSizeBody).TextColor(t.Warning)
	case state.Kind == captureRuntimeCleanupFailed:
		ui.Text(c, "应用接管：清理未完成").FontSize(fontSizeBody).TextColor(t.Danger).
			Tooltip(state.Error)
	case status.CleanupPending:
		ui.Text(c, "应用接管：上次的清理还没完成").FontSize(fontSizeBody).TextColor(t.Warning)
	case status.Error != "":
		ui.Text(c, "应用接管：需检查").FontSize(fontSizeBody).TextColor(t.Danger).
			Tooltip(status.Error)
	default:
		ui.Text(c, "应用接管：未启用").FontSize(fontSizeBody).TextColor(t.TextMuted)
		// 没开始接管时直接把「还差什么」写在这里：EasyConnect 没有全局 TUN，
		// 这一档就是它唯一的透明入口，不能只在下拉里默默少一项。
		if reason := a.captureBlocker(captureAppCapture); reason != "" {
			ui.Text(c, reason).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
		}
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		if status.Error != "" && ui.Button(c, "查看失败原因").FontSize(fontSizeMeta).Clicked() {
			a.toast = status.Error
		}
		if status.Busy && a.resourceTUN != nil && ui.Button(c, "取消接管").FontSize(fontSizeMeta).Clicked() {
			a.stopAppCaptureByUser()
		}
		if status.CleanupPending && a.resourceTUN != nil && ui.Button(c, "重试清理").FontSize(fontSizeMeta).Clicked() {
			a.resourceTUN.Stop()
		}
		if ui.Button(c, "接管日志").FontSize(fontSizeMeta).Clicked() {
			a.openTUNLog()
		}
	})
}
