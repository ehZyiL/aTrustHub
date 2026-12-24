package desktop

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/license"
	"github.com/ehzyil/connect-hub/internal/model"
)

type settingsDraft struct {
	open bool
	// section 是设置页的当前分区 id（通用/网络与接管/日志/关于/维护/备份）。
	section int
	// tab 是分区标签在 Segmented 里的下标。它和 section 不是一回事：
	// Linux/macOS 上没有「维护」，标签少一个，用下标当分区 id 会串页。
	tab int
	// mode 是接管方式下拉的绑定值，每帧从真实状态回读。
	mode string
	// autoRestoreAppCapture 是「启动/登录后自动恢复应用接管」的草稿值。
	autoRestoreAppCapture bool
	// appearance 是颜色模式下拉的草稿值（跟随系统 / 浅色 / 深色）。
	appearance string
	// theme 是主题色系的草稿值（blue / green / purple）。
	theme string
	// zoom 是界面缩放下拉的草稿值（"110%" 这类文案）。
	zoom string
	// quitOnClose 是「关闭主窗口时退出程序」的草稿值（仅 Windows）。
	quitOnClose bool
	host        string
	port        string
	// proxyUser / proxyPass guard the listeners when host is not loopback.
	proxyUser     string
	proxyPass     string
	interval      string
	routing       string
	aggregate     bool
	autoReconnect bool
	secretStore   string
	// hideDock hides the macOS Dock icon; the menu bar icon takes over.
	hideDock bool
	// simpleMode 是简单模式开关的绑定值。它只是界面绑定：真正的持久化与
	// 概念收敛在 setSimpleMode 里，所以它不参与 settingsDirty。
	simpleMode      bool
	autoCheckUpdate bool
	err             string
}

// 设置页的分区编号：多 tab 共用这一个字段。
const (
	settingGeneral = iota
	settingNetwork
	settingLogs
	settingAbout
	settingMaintenance
	settingBackup
)

// settingsTab 把标签和分区 id 绑在一起。
//
// 之前是「按下标当分区 id」，Linux 上没有「维护」标签，标签少一个但 id 没变，
// 点「备份」（第 5 个标签）实际进的是 Windows 才有的清理页，
// 于是在 Linux 上看到「深信服组件与网络驱动残留」。
type settingsTab struct {
	id    int
	label string
}

// settingsTabs 返回本平台可见的分区，顺序就是标签顺序。
func settingsTabs() []settingsTab {
	tabs := []settingsTab{
		{settingGeneral, "通用"},
		{settingNetwork, "网络与接管"},
		{settingLogs, "日志"},
		{settingBackup, "备份"},
	}
	if supportsCleanup() {
		tabs = append(tabs, settingsTab{settingMaintenance, "维护"})
	}
	// 「关于」按惯例收在最后：它是版本、数据目录、退出这类信息与收尾动作，
	// 不该夹在会用到的功能中间。
	return append(tabs, settingsTab{settingAbout, "关于"})
}

// settingsPage 是整页设置：顶部切换分区，改动即时生效。
// 原来散在页脚与顶栏的东西——版本、数据目录、运行日志、退出、接管开关——
// 全部收进这里，主界面因此只剩导航与内容。
func (a *app) settingsPage(c *ui.Context) {
	t := c.Theme()
	d := &a.settings
	ui.Column(c).Grow(1).MinHeight(0).Gap(8).Children(func() {
		pageBar(c, "", "", func() {
			if d.section == settingGeneral || d.section == settingNetwork {
				ui.Text(c, "改动即时生效").FontSize(fontSizeMeta).TextColor(t.TextMuted)
			}
			if quietButton(c, "返回").Label("关闭设置").FontSize(fontSizeMeta).TextColor(t.TextMuted).Clicked() {
				d.open = false
			}
		})
		ui.Row(c).Children(func() {
			tabs := settingsTabs()
			labels := make([]string, len(tabs))
			index := 0
			for i, tab := range tabs {
				labels[i] = tab.label
				if tab.id == d.section {
					index = i
				}
			}
			d.tab = index
			ui.Segmented(c, &d.tab, labels...).Label("设置分类").Background(t.SurfaceHover).Radius(radiusControl)
			// 用户点了标签：把下标翻译回分区 id，别让两者错位。
			if d.tab >= 0 && d.tab < len(tabs) {
				d.section = tabs[d.tab].id
			}
		})
		divider(c)
		if d.section == settingLogs {
			a.logsSection(c)
			// 日志页自己也可能是失败动作的发起处（清空、复制），错误不能
			// 因为这一条提前 return 就吞掉。
			settingsError(c, d)
			return
		}
		ui.Scroll(c).Grow(1).MinHeight(0).ScrollbarInsets(6, 2, 6, 0).Children(func() {
			ui.Column(c).Padding(0, 12, 0, 0).Gap(8).Children(func() {
				switch d.section {
				case settingNetwork:
					a.captureSection(c)
				case settingAbout:
					a.aboutSection(c)
				case settingMaintenance:
					a.maintenanceSection(c)
				case settingBackup:
					a.backupSection(c)
				default:
					a.generalSection(c)
				}
			})
		})
		settingsError(c, d)
	})
}

// settingsError 画设置页底部的错误行。它在分区切换的早退分支里也要走一次，
// 所以单独抽出来。
func settingsError(c *ui.Context, d *settingsDraft) {
	if d.err == "" {
		return
	}
	ui.Text(c, d.err).FontSize(fontSizeMeta).TextColor(c.Theme().Danger)
}

// generalSection 是原来的设置弹窗内容，按整页排版重新分好组。
// 简单模式下只保留外观与日常开关，专业项收起来（开关就在最上面）。
func (a *app) generalSection(c *ui.Context) {
	if a.desktopAuth != nil {
		settingsGroup(c, "桌面授权", func() {
			view := *a.desktopAuth.view.Load()
			ui.Text(c, view.message).FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted).Wrap()
			if run := a.desktopAuth.live.Load(); run != nil {
				licenseView := run.View()
				if licenseView.State == license.DesktopRunActive {
					ui.Text(c, desktopOptionalFeatures(licenseView, supportsCleanup())).FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted).Wrap()
				}
			}
			a.desktopAuthActions(c, view)
		})
	}
	settingsGroup(c, "显示与主题", func() {
		a.simpleModeField(c)
		a.appearanceFields(c)
	})
	settingsGroup(c, "启动与连接", func() {
		a.commonSwitches(c)
	})
	a.lanShareSection(c)
	if !a.simpleMode() {
		settingsGroup(c, "代理与分流", func() {
			a.proxySettings(c)
		})
	}
}

const (
	unifiedEntryHint = "统一入口是本机上的 SOCKS5/HTTP 代理入口，把应用代理指向它即可经已连接接入点访问内网。"
	appCaptureHint   = "应用接管按接入点授权的网段和域名接管内网流量，不修改公网默认路由；仅需接管指定软件时请使用「本机软件」。"
)

// settingsGroup 是设置页里的扁平分组：只靠标题与留白分隔，避免一层层卡片框。
func settingsGroup(c *ui.Context, title string, content func()) {
	ui.Column(c).Padding(2, 0).Gap(8).Children(func() {
		ui.Text(c, title).FontSize(fontSizeSection).Bold()
		content()
	})
}

// settingsCardGroup 保留卡片容器，给备份、清理、局域网分享这类步骤/操作密集的页面
// 做边界；设置页的通用/网络/关于继续用扁平分组。
func settingsCardGroup(c *ui.Context, title string, content func()) {
	t := c.Theme()
	ui.Column(c).Padding(12, 12).Gap(8).Radius(radiusCard).Border(1, hairline(t)).
		Background(t.Surface).Children(func() {
		ui.Text(c, title).FontSize(fontSizeSection).Bold()
		content()
	})
}

func (a *app) proxySettings(c *ui.Context) {
	t := c.Theme()
	d := &a.settings
	ui.Field(c, "监听地址", func() {
		if a.desktopAuth != nil {
			ui.Text(c, model.DefaultSettings().ListenHost)
			return
		}
		e := ui.TextInput(c, &d.host).Placeholder("127.0.0.1").Width(180)
		// 文本项在回车或失焦时落盘，免得每敲一个字就写一次配置。
		if e.Submitted() || e.PressedOutside() {
			a.applySettingsIfChanged()
		}
	})
	ui.Row(c).Gap(12).AlignItems(ui.End).Children(func() {
		ui.Field(c, "统一入口端口", func() {
			e := ui.TextInput(c, &d.port).Width(110)
			if e.Submitted() || e.PressedOutside() {
				a.applySettingsIfChanged()
			}
		})
		ui.Field(c, "健康检查间隔（秒）", func() {
			e := ui.TextInput(c, &d.interval).Width(110)
			if e.Submitted() || e.PressedOutside() {
				a.applySettingsIfChanged()
			}
		})
	})
	ui.Field(c, "分流模式", func() {
		if selectBox(c, &d.routing, routingLabelStrings()).Changed() {
			a.applySettingsIfChanged()
		}
	})
	if a.desktopAuth != nil {
		ui.Text(c, "普通 SOCKS/HTTP 代理仅供本机使用。局域网访问请使用「局域网分享」。").
			FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
		return
	}
	if !model.IsLoopbackHost(strings.TrimSpace(d.host)) {
		ui.Row(c).Gap(12).AlignItems(ui.End).Wrap().Children(func() {
			ui.Field(c, "代理用户名", func() {
				e := ui.TextInput(c, &d.proxyUser).Placeholder(model.ProxyUsernameDefault).Width(150)
				if e.Submitted() || e.PressedOutside() {
					a.applySettingsIfChanged()
				}
			})
			ui.Field(c, "代理密码", func() {
				e := ui.TextInput(c, &d.proxyPass).Password().Width(220)
				if e.Submitted() || e.PressedOutside() {
					a.applySettingsIfChanged()
				}
			})
			if ui.Button(c, "重新生成").FontSize(fontSizeMeta).Clicked() {
				d.proxyUser = model.ProxyUsernameDefault
				d.proxyPass = model.NewProxyPassword()
				a.saveSettings()
			}
			if ui.Button(c, "复制密码").FontSize(fontSizeMeta).Clicked() {
				a.copyText(strings.TrimSpace(d.proxyPass))
			}
		})
		ui.Text(c, "局域网访问需要认证：SOCKS5 用这组用户名/密码，HTTP 代理也要同一组；"+
			"SOCKS4 在需要认证时不可用；密码存在配置文件（仅本用户可读），不进系统凭据库。").
			FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
	}
	ui.Text(c, "监听 127.0.0.1 只有本机能用，不需要密码；要让局域网里的设备用，"+
		"改成 0.0.0.0（或本机的内网地址），此时必须设置代理密码。").
		FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
}

// simpleModeField 是简单模式的开关与出口。开了之后专业设置收起，
// 「显示全部设置」是唯一的回来路径，所以它就挨着开关放。
func (a *app) simpleModeField(c *ui.Context) {
	t := c.Theme()
	d := &a.settings
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		if ui.Checkbox(c, &d.simpleMode, "简单模式").Changed() {
			a.setSimpleMode(d.simpleMode)
		}
		if a.simpleMode() {
			if ui.Button(c, "显示全部设置").FontSize(fontSizeMeta).Clicked() {
				d.simpleMode = false
				a.setSimpleMode(false)
			}
		}
	})
	ui.Text(c, "简单模式把首屏收成一张卡和一个网址输入框（接入点多于一个时仍列成清单）；"+
		"专业设置按默认值跑，要看或改它们用「显示全部设置」。").
		FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
}

// appearanceFields 是颜色模式与主题配色：任何模式下都要能改。
func (a *app) appearanceFields(c *ui.Context) {
	t := c.Theme()
	d := &a.settings
	ui.Field(c, "颜色模式", func() {
		if selectBox(c, &d.appearance, appearanceLabels()).Changed() {
			a.applySettingsIfChanged()
		}
	})
	ui.Field(c, "界面缩放", func() {
		if selectBox(c, &d.zoom, zoomLabels()).Changed() {
			a.applySettingsIfChanged()
		}
	})
	a.themeCards(c)
	ui.Text(c, "跟随系统时，窗口外观跟着操作系统的深浅设置变；浅色与深色会把外观固定下来。").
		FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
	ui.Text(c, "界面缩放会把整个窗口的内容一起放大或缩小，高分屏或系统字号调大时用它。").
		FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
}

// commonSwitches 是几个日常开关。「开启统一入口 SOCKS5」只在完整模式下出现：
// 简单模式唯一的代理地址就是它，关掉这一档就没意义了。
func (a *app) commonSwitches(c *ui.Context) {
	d := &a.settings
	ui.Column(c).Gap(4).Children(func() {
		if !a.simpleMode() {
			if ui.Checkbox(c, &d.aggregate, "开启统一入口 SOCKS5").Changed() {
				a.applySettingsIfChanged()
			}
		}
		if ui.Checkbox(c, &d.autoReconnect, "连接断开时自动重连").Changed() {
			a.applySettingsIfChanged()
		}
		if supportsDockToggle() {
			if ui.Checkbox(c, &d.hideDock, "关闭后隐藏 Dock 图标").Changed() {
				a.applySettingsIfChanged()
			}
		}
		// 「关闭窗口时退出程序」只在 Linux/Windows 有，并进同一个勾选区。
		a.quitOnCloseSwitch(c)
	})
	if !a.simpleMode() {
		ui.Text(c, unifiedEntryHint).FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted).Wrap().MaxWidth(560)
	}
	if a.quitOnCloseSupported() {
		ui.Text(c, quitOnCloseHint()).FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted).Wrap().MaxWidth(560)
	}
}

// captureSection 是「网络与接管」：接管方式是一个下拉，状态与诊断在下面。
func (a *app) captureSection(c *ui.Context) {
	settingsGroup(c, "接管方式", func() { a.captureSettings(c) })
	settingsGroup(c, "状态与日志", func() { a.captureStatusGroup(c) })
}

func (a *app) captureSettings(c *ui.Context) {
	t := c.Theme()
	d := &a.settings
	d.autoRestoreAppCapture = a.cfg.Settings.AutoRestoreAppCapture
	// 切换是异步的：进行中显示目标档位并禁用下拉。直接读 captureMode()
	// 会读到还没落地的旧档，用户看到「选了又弹回去」。
	if pending := a.captureSwitchPending(); pending != "" {
		d.mode = pending
		selectBox(c, &d.mode, a.captureModes()).Label("选择接管方式").Disabled(true)
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c)
			ui.Text(c, "正在切换到「"+pending+"」…").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		})
	} else {
		// 下拉反映真实状态；用户改选时由 applyCaptureMode 负责先关掉其他方式。
		d.mode = a.captureMode()
		if selectBox(c, &d.mode, a.captureModes()).Label("选择接管方式").Changed() {
			a.applyCaptureMode(d.mode)
		}
	}
	description := "系统网络保持原样。登录后仍可从接入点打开代理浏览器。"
	switch a.captureMode() {
	case captureSystem:
		description = "使用系统代理设置的应用会通过代理访问网络。"
	case captureGlobalTUN:
		description = "使用 aTrust 会话接管整机 IPv4 TCP 流量。"
	case captureAppCapture:
		description = "根据接入点授权的网段和域名接管内网流量，不修改公网默认路由。支持 IPv4 TCP 和 DNS，UDP 为试验功能。仅需接管指定软件时，请使用「本机软件」。"
	}
	ui.Text(c, description).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
	if supportsResourceTUN() {
		if ok, reason := autoCaptureSupportedFn(); ok {
			if ui.Checkbox(c, &d.autoRestoreAppCapture,
				"启动 / 登录后自动恢复应用接管").Tooltip(appCaptureHint).Changed() {
				if err := a.setAutoRestoreAppCapture(d.autoRestoreAppCapture); err != nil {
					// 关闭失败也会强制本次运行保持关闭；不要在界面上又勾回去。
					d.autoRestoreAppCapture = false
					a.toast = "保存自动恢复设置失败：" + err.Error()
				}
			}
			ui.Text(c, "网络助手就绪且有在线接入点（网关）时自动恢复。手动切换或取消接管会关闭此选项；取消勾选只影响下次恢复。").
				FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(620)
			// 上次用的是应用接管、本次却没有自动接管：把原因写在用户看得见的地方，
			// 而不是让人对着一个「不使用」猜。
			if a.cfg.Settings.CaptureMode == model.CaptureModeApp &&
				!a.cfg.Settings.AutoRestoreAppCapture && a.captureMode() == captureOff {
				ui.Text(c, "上次使用的是「应用接管」，本次未自动接管；勾选上面的选项后，下次启动或登录时会自动接管。").
					FontSize(fontSizeMeta).TextColor(t.Warning).Wrap().MaxWidth(620)
			}
			if line := a.autoCaptureStatusLine(); line != "" {
				color := t.TextMuted
				if a.autoCapturePaused() {
					color = t.Warning
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, line).FontSize(fontSizeMeta).TextColor(color).Wrap().MaxWidth(560)
					if a.autoCapturePaused() && ui.Button(c, "重试").FontSize(fontSizeMeta).Clicked() {
						a.retryAutoCapture()
					}
				})
			}
		} else {
			ui.Text(c, "自动恢复不可用："+reason).
				FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(620)
			// 说清实际后果：没有这个开关时，重启就是会回到「不使用」。
			ui.Text(c, "重启后接管方式会回到「不使用」，需要时在下拉里重新选一次。").
				FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(620)
		}
	}
}

func (a *app) captureStatusGroup(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Text(c, "当前接管："+a.captureMode()).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		if a.simpleMode() {
			return
		}
		agg := a.mgr.Aggregate()
		ui.Row(c).Grow(1)
		if agg.Running {
			addr := "socks5://" + displayAddr(agg.Addr)
			ui.Text(c, addr).Font("monospace").FontSize(fontSizeMeta).TextColor(t.TextMuted)
			if ui.Button(c, "复制入口").Label("复制统一入口地址").FontSize(fontSizeMeta).Clicked() {
				a.copyText(addr)
			}
		} else {
			ui.Text(c, "统一入口未监听").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
	})
	a.captureStatus(c)
}

// aboutSection 是「关于」：版本、许可证、更新、项目主页、数据目录与退出。
func (a *app) aboutSection(c *ui.Context) {
	t := c.Theme()
	d := &a.settings
	settingsGroup(c, "版本与链接", func() {
		ui.Text(c, appName+" "+appBuild+" · 源码许可证：GNU AGPL v3").FontSize(fontSizeBody).TextColor(t.TextMuted).Wrap()
		ui.Column(c).Gap(4).Children(func() {
			if ui.Checkbox(c, &d.autoCheckUpdate, "自动检查更新（启动时及之后每天检查一次，发现新版本时在状态栏提示）").Changed() {
				a.applySettingsIfChanged()
			}
		})
		ui.Row(c).Gap(8).Wrap().Children(func() {
			checkLabel := "检查更新"
			if a.updateChecking.Load() {
				checkLabel = "正在检查…"
			}
			if ui.Button(c, checkLabel).FontSize(fontSizeMeta).Clicked() {
				go a.checkForUpdate(true)
			}
			if ui.Button(c, "查看许可证").FontSize(fontSizeMeta).Clicked() {
				a.openLicenseNotice()
			}
			if ui.Button(c, "使用说明").FontSize(fontSizeMeta).Clicked() {
				a.openQuickstart()
			}
			// 授权发行包提供对应发行渠道的版本入口，避免将用户带到不匹配的下载源。
			if a.projectPageVisible() {
				if ui.Button(c, "项目主页").FontSize(fontSizeMeta).Clicked() {
					a.openProject()
				}
			} else if ui.Button(c, "历史版本").FontSize(fontSizeMeta).Clicked() {
				a.openReleases()
			}
			if ui.Button(c, "打开数据目录").FontSize(fontSizeMeta).Clicked() {
				if err := mygo.Shell.OpenPath(a.dir); err != nil {
					a.toast = "打不开数据目录：" + err.Error()
				}
			}
		})
		a.updateControls(c)
	})
	settingsGroup(c, "退出应用", func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "彻底退出程序，托盘图标也会关闭。").
				FontSize(fontSizeMeta).TextColor(t.TextMuted).Grow(1).MinWidth(0).Wrap()
			if ui.Button(c, "退出 "+appName).FontSize(fontSizeMeta).Shrink(0).Clicked() {
				a.quitAsk = true
			}
		})
	})
}
