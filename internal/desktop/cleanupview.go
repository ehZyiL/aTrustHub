package desktop

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/cleanup/contract"
	"github.com/ehzyil/connect-hub/internal/components"
)

// maintenanceSection 是 Windows 的组件与驱动清理页。
//
// 它不按平台自己拦：可见性由 settingsTabs 决定（非 Windows 不生成「维护」标签），
// 而清理用例在 Linux 上也要能直接渲染这一页。
func (a *app) maintenanceSection(c *ui.Context) {
	s := &a.cleanup
	t := c.Theme()
	licensed := a.desktopFeatureAllowed("cleanup.run")
	canClean := licensed && !s.recoveryOpen
	settingsCardGroup(c, "深信服组件与网络驱动残留", func() {
		switch {
		case s.recoveryOpen:
			ui.Text(c, "正在查看备份与恢复；关闭恢复面板后可以继续扫描和清理。").FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		case !licensed:
			// 按钮留在原位但置灰：直接藏掉会让人以为功能被删了，而不是「没权限」。
			ui.Text(c, "当前许可无法执行扫描与清理。请联系管理员开通，再到「桌面授权」点「检查授权」。").
				FontSize(fontSizeMeta).TextColor(t.Warning).Wrap()
		default:
			ui.Text(c, "扫描和清理按任务运行。先通过原厂商客户端或其卸载入口卸载，再检查残留；深度项默认不选。").FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		}
		ui.Row(c).Gap(8).Children(func() {
			// 恢复面板复用这一段，那里不摆扫描按钮。
			if !s.recoveryOpen && ui.Button(c, "扫描残留").Disabled(!licensed || s.busy).Clicked() {
				a.startCleanup(contract.Request{Request: components.Request{Operation: contract.Scan}})
			}
			if ui.Button(c, "查询备份").Disabled(s.busy).Clicked() {
				a.startCleanup(contract.Request{Request: components.Request{Operation: contract.List}})
			}
			if ui.Button(c, "打开清理记录目录").Clicked() {
				if err := mygo.Shell.OpenExternal(filepath.Join(a.dir, "cleanup")); err != nil {
					s.view.Component.Detail = err.Error()
				}
			}
			if s.busy && ui.Button(c, "取消任务").Clicked() {
				a.cancelCleanup()
			}
		})
		if s.view.Component.Detail != "" {
			ui.Text(c, s.view.Component.Detail).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		}
		if len(s.view.Installed) > 0 {
			for _, name := range s.view.Installed {
				ui.Text(c, "已安装："+name).FontSize(fontSizeMeta)
			}
			if ui.Button(c, "打开 Windows 卸载设置").Clicked() {
				if err := mygo.Shell.OpenExternal("ms-settings:appsfeatures"); err != nil {
					s.view.Component.Detail = err.Error()
				}
			}
		}
		if s.view.Result.Truncated {
			ui.Text(c, "结果较多，本页仅显示有限条目；完整扫描保留在本次任务记录中。").FontSize(fontSizeMeta).TextColor(t.Warning).Wrap()
		}
		if canClean && len(s.view.Findings) > 0 {
			ui.Scroll(c).MaxHeight(260).Children(func() {
				ui.Column(c).Gap(8).Children(func() {
					for _, f := range s.view.Findings {
						v := s.selected[f.ID]
						label := fmt.Sprintf("[%s] %s · %s", f.Group, f.Title, f.Detail)
						if f.Deep {
							label = "深度项 · " + label
						}
						if !s.busy && ui.Checkbox(c, &v, label).Changed() {
							s.selected[f.ID] = v
						} else if s.busy {
							ui.Text(c, label).FontSize(fontSizeMeta).Wrap()
						}
					}
				})
			})
			if ui.Button(c, "备份并清理所选项").Disabled(s.busy).Clicked() {
				s.confirm = contract.Apply
			}
		}
		if s.view.Done && s.view.Operation == contract.Scan && s.view.Result.Outcome == "complete" {
			ui.Text(c, fmt.Sprintf("扫描完成，发现 %d 项。", s.view.Result.Total)).FontSize(fontSizeMeta).Font("monospace")
		}
		if s.view.Done && (s.view.Operation == contract.Apply || s.view.Operation == contract.Restore) {
			ui.Text(c, fmt.Sprintf("成功 %d 项 · 已不存在/跳过 %d 项 · 失败 %d 项 · 重启生效 %d 项", s.view.Result.OK, s.view.Result.Skipped, s.view.Result.Failed, s.view.Result.Reboot)).FontSize(fontSizeMeta).Font("monospace").Wrap()
			if s.view.Result.BackupID != "" {
				ui.Text(c, "备份："+s.view.Result.BackupID).FontSize(fontSizeMeta).Wrap()
			}
		}
	})
	if len(s.view.Backups) > 0 {
		settingsCardGroup(c, "备份与恢复", func() {
			for _, b := range s.view.Backups {
				ui.Row(c).Gap(8).Children(func() {
					ui.Text(c, fmt.Sprintf("%s · 文件 %d · 注册表 %d · 证书 %d · 策略 %d", b.CreatedAt.Format("2006-01-02 15:04"), b.Files, b.Registry, b.Certificates, b.Policies)).FontSize(fontSizeMeta).Font("monospace")
					if ui.Button(c, "恢复此备份").Disabled(s.busy).Clicked() {
						s.backupID = b.ID
						s.confirm = contract.Restore
					}
				})
			}
		})
	}
	if (s.confirm == contract.Restore || canClean && s.confirm == contract.Apply) && !s.busy {
		settingsCardGroup(c, "确认操作", func() {
			ui.Text(c, "清理会修改所选系统组件；备份可恢复已保存的文件、注册表和证书，驱动或程序可能仍需重新安装。取消会等待当前单项操作完成。").FontSize(fontSizeMeta).Wrap()
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "确认执行").Clicked() {
					op := s.confirm
					s.confirm = ""
					a.startCleanup(contract.Request{Request: components.Request{Operation: op}, BackupID: s.backupID})
				}
				if ui.Button(c, "返回检查").Clicked() {
					s.confirm = ""
				}
			})
		})
	}
	if len(s.view.Logs) > 0 {
		settingsCardGroup(c, "任务进度", func() {
			ui.Scroll(c).MaxHeight(180).Children(func() {
				ui.Column(c).Gap(4).Children(func() {
					for _, line := range s.view.Logs {
						ui.Text(c, line).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
					}
				})
			})
		})
	}
}

func (a *app) cleanupRecoveryView(c *ui.Context) {
	if !a.cleanup.recoveryOpen {
		return
	}
	ui.Modal(c, &a.cleanup.recoveryOpen, func() {
		ui.Column(c).Width(a.dialogWidth(dialogWide)).Gap(12).Children(func() {
			dialogHeader(c, "恢复清理备份", "查询此电脑上的备份，选择需要恢复的记录。")
			ui.Scroll(c).MaxHeight(a.dialogBodyMaxHeight()).Children(func() {
				a.maintenanceSection(c)
			})
			dialogFooter(c, func() {
				if ui.Button(c, "关闭").Clicked() {
					a.cleanup.recoveryOpen = false
				}
			})
		})
	})
}
