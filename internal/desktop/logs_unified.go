package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

const (
	logCategoryAll = iota
	logCategoryAccess
	logCategoryRuntime
	logCategoryCapture
)

const (
	logCaptureSource = "capture"
	logTUNSource     = "tun"
)

func (a *app) appLogf(format string, args ...any) {
	if a.bus != nil {
		a.bus.Add("app", fmt.Sprintf(format, args...))
	}
}

func logEntryCategory(e vpn.LogEntry) int {
	switch e.Source {
	case vpn.AccessOK, vpn.AccessFail:
		return logCategoryAccess
	case logCaptureSource, logTUNSource:
		return logCategoryCapture
	default:
		return logCategoryRuntime
	}
}

func logMatches(e vpn.LogEntry, category, result int) bool {
	if category != logCategoryAll && logEntryCategory(e) != category {
		return false
	}
	if category == logCategoryAccess {
		return result == 0 || result == 1 && e.Source == vpn.AccessOK || result == 2 && e.Source == vpn.AccessFail
	}
	return true
}

func filterLogEntries(entries []vpn.LogEntry, category, result int) []vpn.LogEntry {
	filtered := make([]vpn.LogEntry, 0, len(entries))
	for _, e := range entries {
		if logMatches(e, category, result) {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

// Copy uses the same category/result predicate as the list, including records
// on other pages. Keep timestamps and raw sources useful for diagnostics.
func formatLogEntries(entries []vpn.LogEntry) string {
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "%s [%s] %s\n", e.At.Format("2006-01-02 15:04:05"), e.Source, e.Line)
	}
	return b.String()
}

func (a *app) openLogs(category int) {
	a.logCategory = category
	a.accessFilter = 0
	a.logPage = 0
	a.openSettingsAt(settingLogs)
}

func (a *app) logsSection(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Children(func() {
		if ui.Segmented(c, &a.logCategory, "全部", "访问", "运行", "TUN／接管").Label("日志分类").Changed() {
			a.logPage = 0
		}
	})
	all := a.bus.Tail(0)
	if a.logCategory == logCategoryAccess {
		var succeeded, failed int
		for _, e := range all {
			if e.Source == vpn.AccessOK {
				succeeded++
			} else if e.Source == vpn.AccessFail {
				failed++
			}
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.Segmented(c, &a.accessFilter, "全部结果", "成功", "失败").Label("筛选访问结果").Changed() {
				a.logPage = 0
			}
			ui.Text(c, fmt.Sprintf("成功 %d · 失败 %d", succeeded, failed)).FontSize(fontSizeMeta).Font("monospace").TextColor(t.TextMuted)
		})
	}
	entries := filterLogEntries(all, a.logCategory, a.accessFilter)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, fmt.Sprintf("本次运行缓存 · 筛选结果 %d 条", len(entries))).FontSize(fontSizeMeta).Font("monospace").TextColor(t.TextMuted)
		ui.Row(c).Grow(1)
		if ui.Button(c, "复制筛选结果").FontSize(fontSizeMeta).Clicked() {
			a.copyText(formatLogEntries(entries))
		}
		if ui.Button(c, "清空筛选结果").FontSize(fontSizeMeta).Clicked() {
			category, result := a.logCategory, a.accessFilter
			a.bus.ClearMatching(func(e vpn.LogEntry) bool { return logMatches(e, category, result) })
			entries = nil
			a.logPage = 0
		}
	})
	ui.Text(c, "按最新记录排序；复制和清空包含筛选后的所有页，清空仅影响窗口缓存。").FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
	pages := max(1, (len(entries)+logRenderLimit-1)/logRenderLimit)
	a.logPage = min(max(0, a.logPage), pages-1)
	if pages > 1 {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.Button(c, "上一页").FontSize(fontSizeMeta).Disabled(a.logPage == 0).Clicked() {
				a.logPage--
			}
			ui.Text(c, fmt.Sprintf("第 %d / %d 页 · 每页最多 %d 条", a.logPage+1, pages, logRenderLimit)).FontSize(fontSizeMeta).Font("monospace").TextColor(t.TextMuted)
			if ui.Button(c, "下一页").FontSize(fontSizeMeta).Disabled(a.logPage == pages-1).Clicked() {
				a.logPage++
			}
		})
	}
	end := max(0, len(entries)-a.logPage*logRenderLimit)
	start := max(0, end-logRenderLimit)
	ui.Scroll(c).Grow(1).MinHeight(0).ScrollbarInsets(8, 6, 8, 4).Children(func() {
		if len(entries) == 0 {
			title, hint := "还没有日志", "登录、断开或启动网络接管后，相关记录会显示在这里。"
			if a.logCategory == logCategoryAccess {
				title, hint = "还没有访问记录", "通过接入点或网络接管访问内网后，连接结果会显示在这里。"
				if a.accessFilter != 0 {
					title, hint = "没有符合筛选条件的记录", "切换到全部结果可以查看其他访问记录。"
				}
			} else if a.logCategory == logCategoryCapture {
				title, hint = "还没有 TUN／接管记录", "这里记录启动、恢复和清理；实际连接的成功或失败请切换到“访问”。"
			}
			noResults(c, title, hint)
			return
		}
		ui.Column(c).Padding(0, 12).Radius(radiusCard).Border(1, hairline(t)).Background(t.Surface).Children(func() {
			for i := end - 1; i >= start; i-- {
				if i < end-1 {
					divider(c)
				}
				a.logRow(c, entries[i])
			}
		})
	})
}

func (a *app) logRow(c *ui.Context, e vpn.LogEntry) {
	t := c.Theme()
	ui.Row(c).Padding(8, 2).Gap(8).AlignItems(ui.Start).Children(func() {
		ui.Text(c, e.At.Format("15:04:05")).Font("monospace").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		label, tone := "运行", t.TextMuted
		switch logEntryCategory(e) {
		case logCategoryAccess:
			label, tone = "成功", t.Success
			if e.Source == vpn.AccessFail {
				label, tone = "失败", t.Danger
			}
		case logCategoryCapture:
			label, tone = "接管", t.Accent
		}
		ui.Text(c, label).FontSize(fontSizeMeta).TextColor(tone).Tooltip(e.Source)
		ui.Text(c, e.Line).FontSize(fontSizeMeta).TextColor(t.Text).Grow(1).Wrap()
		if e.Route != nil && ui.Button(c, "详情").Label("路由详情 "+e.Line).FontSize(fontSizeMeta).Clicked() {
			a.routeDetail = e.Route.Detail()
			a.routeDetailOpen = true
		}
	})
}
