package desktop

import (
	"github.com/egoist/mygo/ui"
)

// 图标统一为线性风格：24×24 viewBox、无填充、currentColor 描边、1.5 线宽、
// 圆角线帽与拐角。所有图标集中在这里维护，视图不再各自写 SVG 或文本字形。
var (
	// copyIcon is two overlapping sheets, for "copy this address".
	copyIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg>`))
	// refreshIcon is the two-arrow refresh glyph for "check this session again".
	refreshIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M20 11a8 8 0 0 0-14.5-4.5L4 8"/><path d="M4 4v4h4"/><path d="M4 13a8 8 0 0 0 14.5 4.5L20 16"/><path d="M20 20v-4h-4"/></svg>`))
	// logIcon is a small document-with-lines glyph for the TUN log button.
	logIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z"/><path d="M14 3v6h6"/><path d="M8 13h8"/><path d="M8 17h8"/></svg>`))
	// gearIcon 是设置入口的齿轮。
	gearIcon         = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3.2"/><path d="M19.4 15a1.7 1.7 0 0 0 .34 1.87l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.7 1.7 0 0 0-1.87-.34 1.7 1.7 0 0 0-1 1.56V21a2 2 0 1 1-4 0v-.11a1.7 1.7 0 0 0-1.11-1.56 1.7 1.7 0 0 0-1.87.34l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.7 1.7 0 0 0 .34-1.87 1.7 1.7 0 0 0-1.56-1H3a2 2 0 1 1 0-4h.11a1.7 1.7 0 0 0 1.56-1.11 1.7 1.7 0 0 0-.34-1.87l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.7 1.7 0 0 0 1.87.34H9a1.7 1.7 0 0 0 1-1.56V3a2 2 0 1 1 4 0v.11a1.7 1.7 0 0 0 1 1.56 1.7 1.7 0 0 0 1.87-.34l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.7 1.7 0 0 0-.34 1.87V9a1.7 1.7 0 0 0 1.56 1H21a2 2 0 1 1 0 4h-.11a1.7 1.7 0 0 0-1.56 1z"/></svg>`))
	chevronDownIcon  = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="m6 9 6 6 6-6"/></svg>`))
	chevronRightIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="m9 6 6 6-6 6"/></svg>`))
	checkIcon        = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="m5 12 5 5L20 7"/></svg>`))
	plusIcon         = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M12 5v14M5 12h14"/></svg>`))
	// browserIcon is a window frame for the proxy-browser projects.
	browserIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18"/><path d="M7 6.5h.01"/><path d="M10 6.5h.01"/></svg>`))
	// forwardIcon is a pair of opposite arrows for TCP-forward projects.
	forwardIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M4 8h16"/><path d="m17 5 3 3-3 3"/><path d="M20 16H4"/><path d="m7 13-3 3 3 3"/></svg>`))
	// captureIcon is a shield for per-app capture projects.
	captureIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3 5 6v5c0 4.5 3 7.8 7 10 4-2.2 7-5.5 7-10V6z"/></svg>`))
)

// iconButton draws a small clickable glyph, the same shape as the TUN log
// button, so one-row actions do not take a full button's width.
func iconButton(c *ui.Context, icon *ui.SVG, tooltip string, onClick func()) {
	t := c.Theme()
	btn := ui.ButtonBase(c).Size(32, 32).Radius(radiusControl).AlignItems(ui.Center).
		Label(tooltip).Tooltip(tooltip).Cursor(ui.CursorPointer)
	if btn.Pressed() {
		btn = btn.Background(t.SurfacePressed)
	} else if btn.Hovered() {
		btn = btn.Background(t.SurfaceHover)
	}
	btn.Children(func() {
		ui.Icon(c, icon).Size(16, 16)
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

// selectBox 是统一宽度、左对齐的下拉框，避免各页面宽度和整行拉伸不一致。
func selectBox(c *ui.Context, selected *string, options []string) ui.Element {
	return ui.Select(c, selected, options).Width(selectWidth)
}

// menuPanel 给自绘下拉面板套统一外观：按内容定宽，圆角、发丝描边与投影
// 与卡片一致。配合 ui.PopoverBase 使用，避免框架默认面板再包一圈边框。
func menuPanel(c *ui.Context, panel ui.Element) ui.Element {
	t := c.Theme()
	return panel.Margin(t.Space(1), 0, 0, 0).Padding(t.Space(1)).Gap(t.Space(1)).
		Radius(radiusCard).Background(t.Surface).Border(1, hairline(t)).
		Shadow(0, 8, 24, 0, cardShadow(t))
}

// menuRow 画自绘下拉菜单里的一行：整行可点、内容左对齐。ButtonBase 默认
// 把子元素居中，菜单行必须显式靠左，否则勾选列与文字会随行长摆来摆去。
func menuRow(c *ui.Context, label string, onClick func(), children func()) {
	t := c.Theme()
	item := ui.ButtonBase(c).Padding(4, 8).Radius(radiusControl).Gap(8).
		AlignItems(ui.Center).Justify(ui.Start).Label(label)
	if item.Hovered() {
		item = item.Background(t.SurfaceHover)
	}
	if item.Pressed() {
		item = item.Background(t.SurfacePressed)
	}
	item.Children(children)
	if item.Clicked() && onClick != nil {
		onClick()
	}
}

// quietButton 是次要动作使用的无描边按钮：保留文字、悬停底色与键盘可达，
// 去掉默认那圈描边，避免页面里每个动作都套一个圆框。
func quietButton(c *ui.Context, label string) ui.Element {
	return ui.Button(c, label).Border(0, ui.Transparent)
}

// groupBar 画分组头共用的那一行：折叠箭头、可选状态灯、名称、可选状态文字、
// 计数和右侧动作。资源分组与本机项目分组都用它，两处形状不会走样。
func groupBar(c *ui.Context, collapsed bool, dot ui.Color, name, status, count string, onToggle func(), trailing func()) {
	t := c.Theme()
	label := "折叠 " + name
	if collapsed {
		label = "展开 " + name
	}
	bar := ui.ButtonBase(c).Padding(8, 12).Gap(8).AlignItems(ui.Center).
		Background(t.Background).Label(label).Cursor(ui.CursorPointer)
	if bar.Pressed() {
		bar = bar.Background(t.SurfacePressed)
	} else if bar.Hovered() {
		bar = bar.Background(t.SurfaceHover)
	}
	bar.Children(func() {
		if collapsed {
			ui.Icon(c, chevronRightIcon).Size(16, 16).TextColor(t.TextMuted)
		} else {
			ui.Icon(c, chevronDownIcon).Size(16, 16).TextColor(t.TextMuted)
		}
		if dot != ui.Transparent {
			dotMark(c, 6, dot)
		}
		ui.Text(c, name).FontSize(fontSizeBody).Bold().MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
		if status != "" {
			ui.Text(c, status).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
		ui.Row(c).Grow(1)
		ui.Text(c, count).FontSize(fontSizeMeta).Font("monospace").TextColor(t.TextMuted)
		if trailing != nil {
			trailing()
		}
	})
	if bar.Clicked() && onToggle != nil {
		onToggle()
	}
}

// appMark 画资源行首的字母色块：浅底 + 细描边 + 同色字母，比实心色块安静。
func appMark(c *ui.Context, t *ui.Theme, name string) {
	ui.Row(c).Size(28, 28).Radius(radiusControl).Background(t.Surface).Border(1, hairline(t)).
		AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ui.Text(c, firstRune(name)).FontSize(fontSizeBody).Bold().
			TextColor(glyphColor(t, name))
	})
}

func firstRune(s string) string {
	for _, r := range s {
		return string(r)
	}
	return "应"
}

// pageBar 是每个页面内容顶部的上下文栏：左边标题与计数，右边本页的过滤、搜索
// 与主操作。四个页面都用它，操作位置因此一致。
func pageBar(c *ui.Context, title, count string, trailing func()) {
	t := c.Theme()
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		if title != "" {
			ui.Text(c, title).FontSize(fontSizeLead).Bold()
		}
		if count != "" {
			ui.Text(c, count).FontSize(fontSizeMeta).Font("monospace").TextColor(t.TextMuted)
		}
		ui.Row(c).Grow(1)
		if trailing != nil {
			trailing()
		}
	})
}

// noResults 是列表内的「没有结果」提示：留白、字号与层次统一，
// 与整页空状态（emptyState 类的面板）区分开。
func noResults(c *ui.Context, title, hint string) {
	t := c.Theme()
	ui.Column(c).Padding(24).Gap(4).Center().Children(func() {
		ui.Text(c, title).FontSize(fontSizeBody).Bold()
		if hint != "" {
			ui.Text(c, hint).FontSize(fontSizeMeta).TextColor(t.TextMuted).
				Wrap().MaxWidth(460)
		}
	})
}

// metaCopy draws "key value" with the copy glyph right next to the value: a
// loose row gap left the icon floating far from what it copies.
func metaCopy(c *ui.Context, t *ui.Theme, key, value, tooltip string, onClick func()) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, key).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		ui.Text(c, value).FontSize(fontSizeMeta).Font("monospace").TextColor(t.Text)
		btn := ui.ButtonBase(c).Padding(4).Radius(radiusControl).AlignItems(ui.Center).
			Label(tooltip).Tooltip(tooltip).Cursor(ui.CursorPointer)
		if btn.Pressed() {
			btn = btn.Background(t.SurfacePressed)
		} else if btn.Hovered() {
			btn = btn.Background(t.SurfaceHover)
		}
		btn.Children(func() {
			ui.Icon(c, copyIcon).Size(16, 16)
		})
		if btn.Clicked() && onClick != nil {
			onClick()
		}
	})
}

func meta(c *ui.Context, t *ui.Theme, key, value string) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, key).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		ui.Text(c, value).FontSize(fontSizeMeta).Font("monospace").TextColor(t.Text)
	})
}

// ---- dialogs ----

// 弹窗共用的宽度档位：确认类窄、详情类常规、表单类宽。
const (
	dialogNarrow  float32 = 460
	dialogRegular float32 = 560
	dialogWide    float32 = 640
)

// dialogHeader 是弹窗标题区：标题、可选的副标题，下面一条分隔线。
// 所有弹窗都从这里开始，字号、间距和分隔线才不会各写一套。
func dialogHeader(c *ui.Context, title, subtitle string) {
	t := c.Theme()
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, title).FontSize(fontSizeTitle).Bold()
		if subtitle != "" {
			ui.Text(c, subtitle).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		}
	})
	divider(c)
}

// dialogFooter 是弹窗底部动作区：分隔线 + 一行按钮，左侧留给删除之类的
// 次要动作，右侧放取消与确认。
func dialogFooter(c *ui.Context, fn func()) {
	divider(c)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(fn)
}

// 弹窗正文的高度上下限（DIP）：太小看不见内容，太大则把页脚挤出面板。
const (
	dialogBodyMin float32 = 140
	dialogBodyMax float32 = 380
)

// dialogBodyMaxHeight 计算弹窗内滚动正文的安全高度上限：
// 从窗口内容区高度中预留出充足空间，包括：
// - Modal 面板外层相对窗口的上下边距（mygo 预留 40 DIP）
// - Modal 面板内部 padding（上下各 20 DIP，共 40 DIP）
// - dialogHeader（约 50 DIP）
// - dialogFooter（约 45 DIP）
// - 容器内组件间距 Gap（约 20 DIP）
// - 安全缓冲裕量（约 45 DIP，适应不同 DPI、系统字号与窗口修饰）
// 固定开销总计预留 240 DIP。在窗口高度 600 时正文约 320 DIP，在最小高度 520 时正文约 248 DIP。
// 这样可以确保弹窗在任何屏幕和窗口缩放比例下，底部的保存/取消按钮永远 100% 显露在视口内。
func (a *app) dialogBodyMaxHeight() float32 {
	h := a.windowH - 240
	if h < dialogBodyMin {
		h = dialogBodyMin
	}
	if h > dialogBodyMax {
		h = dialogBodyMax
	}
	return h
}

// dialogMargin 是弹窗两侧给自己留的余量。Modal 面板自己还要从窗口边缘让开
// 约 40 DIP，所以这个值必须大于 80：720 的最小窗口减去 80 正好等于 640 的
// 宽弹窗，等于没留呼吸位。
const dialogMargin float32 = 96

// dialogWidth 把三档宽度收进当前窗口。640 的弹窗在 720 宽的窗口里只靠
// Modal 自己的边距撑着，系统缩放一放大就贴边；窄窗口按可用宽度收窄，宽窗口
// 照旧用档位。limit 不为正时（窗口异常小或首帧没量到宽度）用原档位，绝不
// 返回负宽度。
func (a *app) dialogWidth(preferred float32) float32 {
	if a.windowW <= 0 {
		return preferred
	}
	if limit := a.windowW - dialogMargin; limit > 0 && preferred > limit {
		return limit
	}
	return preferred
}
