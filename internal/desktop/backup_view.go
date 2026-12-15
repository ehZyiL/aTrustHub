package desktop

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/backup"
	"github.com/ehzyil/connect-hub/internal/model"
)

// 备份同步用到的凭据键。WebDAV 密码与备份口令都进系统凭据库，
// 不进 config.json，也不进备份包本身。
const (
	secretBackupPassword   = "backup.webdav.password"
	secretBackupPassphrase = "backup.passphrase"
)

// backupPanel 是设置页「备份」分区的界面状态。
//
// 后台操作只改这里，再用 a.win.Update 通知 UI 线程重画；面板每帧只读快照，
// 避免后台 goroutine 和渲染抢同一份字段。
type backupPanel struct {
	mu        sync.Mutex
	svc       *backup.Service
	svcKey    string
	busy      bool
	testing   bool
	message   string
	failure   string
	plan      *backup.Plan
	snapshots []backup.Snapshot
	status    backup.Status
	loaded    bool
	// dirty 是「配置刚被改过」的信号，自动同步的防抖计时器读它。
	dirty chan struct{}

	// 草稿值：地址、账号、远端目录、密码、口令。
	endpoint    string
	user        string
	password    string
	remoteDir   string
	passphrase  string
	remember    bool
	autoSync    bool
	showSecrets bool
}

// backupView 是渲染用的只读快照。
type backupView struct {
	busy       bool
	testing    bool
	message    string
	failure    string
	plan       *backup.Plan
	snapshots  []backup.Snapshot
	status     backup.Status
	endpoint   string
	user       string
	password   string
	remoteDir  string
	passphrase string
	remember   bool
	autoSync   bool
	show       bool
}

func (a *app) viewBackup() backupView {
	p := &a.backupPanel
	p.mu.Lock()
	defer p.mu.Unlock()
	return backupView{busy: p.busy, testing: p.testing, message: p.message, failure: p.failure, plan: p.plan,
		snapshots: append([]backup.Snapshot(nil), p.snapshots...), status: p.status,
		endpoint: p.endpoint, user: p.user, password: p.password, remoteDir: p.remoteDir,
		passphrase: p.passphrase, remember: p.remember, autoSync: p.autoSync,
		show: p.showSecrets}
}

// loadBackupDrafts 第一次进设置页时把已保存的地址与凭据读进草稿。
func (a *app) loadBackupDrafts() {
	p := &a.backupPanel
	p.mu.Lock()
	if p.loaded {
		p.mu.Unlock()
		return
	}
	p.loaded = true
	p.endpoint = a.cfg.Settings.BackupEndpoint
	p.user = a.cfg.Settings.BackupUser
	p.remoteDir = a.cfg.Settings.BackupRemoteDir
	p.autoSync = a.cfg.Settings.BackupAutoSync
	if value, err := a.store.Secret(secretBackupPassword); err == nil {
		p.password = value
	}
	if value, err := a.store.Secret(secretBackupPassphrase); err == nil {
		p.passphrase = value
		p.remember = value != ""
	}
	p.mu.Unlock()
	// backupService 自己会拿锁，这里先放开，避免重入。
	if service, err := a.backupService(); err == nil {
		status := service.Status()
		items, _ := service.Snapshots().List()
		p.mu.Lock()
		p.status = status
		p.snapshots = items
		p.mu.Unlock()
	}
}

// backupService 按当前设置构造服务；地址变了就重建。
//
// 用 configForBackground 读配置：这个函数既会被 UI 线程调用，也会被后台
// 操作调用，直接读 a.cfg 会和界面上的写入抢同一个结构体。
func (a *app) backupService() (*backup.Service, error) {
	p := &a.backupPanel
	settings := a.configForBackground().Settings
	key := settings.BackupEndpoint + "|" + settings.BackupUser + "|" + settings.BackupRemoteDir
	p.mu.Lock()
	cached, cachedKey := p.svc, p.svcKey
	p.mu.Unlock()
	if cached != nil && cachedKey == key {
		return cached, nil
	}
	password := ""
	if value, err := a.store.Secret(secretBackupPassword); err == nil {
		password = value
	}
	service, err := backup.NewService(a.store, backup.Options{
		DataDir:    a.dir,
		DeviceName: deviceDisplayName(),
		WebDAV: backup.WebDAVConfig{Endpoint: settings.BackupEndpoint,
			Username: settings.BackupUser, Password: password,
			Dir: settings.BackupRemoteDir},
	})
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.svc = service
	p.svcKey = key
	p.mu.Unlock()
	return service, nil
}

// deviceDisplayName 是写进备份包的设备名，冲突副本里也会看到它。
func deviceDisplayName() string {
	return appName
}

// backupPassphrase 取本次操作要用的口令：勾了记住就用凭据库里的。
func (a *app) backupPassphrase() string {
	p := &a.backupPanel
	p.mu.Lock()
	remember := p.remember
	draft := strings.TrimSpace(p.passphrase)
	p.mu.Unlock()
	if remember {
		if value, err := a.store.Secret(secretBackupPassphrase); err == nil && value != "" {
			return value
		}
	}
	return draft
}

// backupRun 在后台跑一次操作：置忙、执行、回写结果，最后刷新状态。
func (a *app) backupRun(label string, fn func(ctx context.Context, svc *backup.Service) (string, error)) {
	p := &a.backupPanel
	p.mu.Lock()
	if p.busy {
		p.mu.Unlock()
		return
	}
	p.busy = true
	p.failure = ""
	p.message = label
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		message := ""
		var failure string
		service, err := a.backupService()
		if err != nil {
			failure = err.Error()
		} else if result, err := fn(ctx, service); err != nil {
			failure = err.Error()
		} else {
			message = result
		}
		// 状态先落在面板上；有没有窗口只影响要不要触发重画。
		var status backup.Status
		var items []backup.Snapshot
		if service != nil {
			status = service.Status()
			items, _ = service.Snapshots().List()
		}
		p.mu.Lock()
		p.busy = false
		p.failure = failure
		p.message = message
		if service != nil {
			p.status = status
			p.snapshots = items
		}
		p.mu.Unlock()
		if a.win != nil {
			a.win.Update(func() {})
		}
	}()
}

// backupSection 是设置页的「备份」分区。
func (a *app) backupSection(c *ui.Context) {
	t := c.Theme()
	a.loadBackupDrafts()
	view := a.viewBackup()
	p := &a.backupPanel

	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, a.backupStatusLine(view)).Font("monospace").FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
		if view.busy || view.testing {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				if view.message != "" {
					ui.Text(c, view.message).FontSize(fontSizeMeta).TextColor(t.Warning).Wrap()
				}
			})
		} else if view.message != "" {
			ui.Text(c, view.message).FontSize(fontSizeMeta).TextColor(t.Text).Wrap().MaxWidth(560)
		}
		if view.failure != "" {
			ui.Text(c, view.failure).FontSize(fontSizeMeta).TextColor(t.Danger).Wrap().MaxWidth(560)
		}
	})

	settingsCardGroup(c, "WebDAV 远端", func() {
		ui.Field(c, "服务器地址", func() {
			ui.TextInput(c, &p.endpoint).Placeholder("https://example.com/dav/user/webdav").Width(360)
		})
		ui.Row(c).Gap(12).AlignItems(ui.End).Wrap().Children(func() {
			ui.Field(c, "用户名", func() {
				ui.TextInput(c, &p.user).Width(180)
			})
			ui.Field(c, "密码", func() {
				input := ui.TextInput(c, &p.password).Width(220)
				if !view.show {
					input = input.Password()
				}
			})
			ui.Field(c, "远端目录", func() {
				ui.TextInput(c, &p.remoteDir).Placeholder("/connect-hub").Width(160)
			})
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			label := "测试连接并保存"
			if view.testing {
				label = "正在测试连接…"
			}
			if ui.Button(c, label).FontSize(fontSizeMeta).Clicked() {
				a.verifyAndSaveBackup()
			}
			ui.Text(c, "先连上、写得进、读得回，才保存这份远端配置。").
				FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		})
		ui.Text(c, "地址、账号、密码只存在本机，不进备份包；坚果云一类服务要用应用专用密码。").
			FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
	})

	settingsCardGroup(c, "备份口令", func() {
		ui.Row(c).Gap(12).AlignItems(ui.End).Wrap().Children(func() {
			ui.Field(c, "口令", func() {
				input := ui.TextInput(c, &p.passphrase).Width(240)
				if !view.show {
					input = input.Password()
				}
				if input.Submitted() || input.PressedOutside() {
					a.applyBackupSettings()
				}
			})
			ui.Column(c).Gap(4).Children(func() {
				if ui.Checkbox(c, &p.remember, "记住口令（存在系统凭据库，用于启动后自动同步）").Changed() {
					a.applyBackupSettings()
				}
				ui.Checkbox(c, &p.showSecrets, "显示密码")
			})
		})
		ui.Text(c, "备份包整包加密，口令丢了就解不开，请自己记牢；口令只参与派生密钥，不会上传。").
			FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
	})

	settingsCardGroup(c, "操作", func() {
		ui.Row(c).Gap(8).Wrap().Children(func() {
			if ui.Button(c, "立即本地备份").FontSize(fontSizeMeta).Clicked() {
				a.backupLocalAction()
			}
			syncLabel := "同步到云端"
			if view.busy {
				syncLabel = "处理中…"
			}
			if ui.Button(c, syncLabel).FontSize(fontSizeMeta).Clicked() {
				a.backupSyncAction(false)
			}
			if ui.Button(c, "从云端恢复").FontSize(fontSizeMeta).Clicked() {
				a.backupPreviewRemoteAction()
			}
			if ui.Button(c, "刷新状态").FontSize(fontSizeMeta).Clicked() {
				a.backupRefreshAction()
			}
		})
		ui.Column(c).Gap(4).Children(func() {
			if ui.Checkbox(c, &p.autoSync, "自动同步（启动后 30 秒，以及改完配置静默 5 分钟后各推一次；需要记住口令）").Changed() {
				a.applyBackupSettings()
			}
		})
	})

	if view.plan != nil {
		a.backupPlanSection(c, view)
	}
	if len(view.snapshots) > 0 {
		settingsCardGroup(c, "本地备份", func() {
			limit := len(view.snapshots)
			if limit > 5 {
				limit = 5
			}
			for _, item := range view.snapshots[:limit] {
				row := item
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf("%s · %s", row.ModTime.Format("2006-01-02 15:04"), humanSize(row.Size))).
						Font("monospace").FontSize(fontSizeMeta).TextColor(t.TextMuted).Grow(1).MinWidth(0).Wrap()
					if ui.Button(c, "恢复").FontSize(fontSizeMeta).Clicked() {
						a.backupPreviewSnapshotAction(row.Name)
					}
				})
			}
			ui.Text(c, "保留最近 10 份，另外每天留一份最多 30 天。").
				FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(560)
		})
	}
}

func (a *app) backupStatusLine(view backupView) string {
	parts := make([]string, 0, 4)
	if view.status.Points > 0 {
		parts = append(parts, fmt.Sprintf("本机 %d 个接入点", view.status.Points))
	}
	if view.status.Rev > 0 {
		parts = append(parts, fmt.Sprintf("版本 %d", view.status.Rev))
	}
	if view.status.LastSyncAt > 0 {
		parts = append(parts, "上次同步 "+time.UnixMilli(view.status.LastSyncAt).Format("01-02 15:04"))
	}
	if view.status.Conflicts > 0 {
		parts = append(parts, fmt.Sprintf("%d 条待处理冲突", view.status.Conflicts))
	}
	if view.status.Remote == "" {
		parts = append(parts, "还没有配置远端")
	}
	if len(parts) == 0 {
		return "还没有备份记录"
	}
	return strings.Join(parts, " · ")
}

// backupPlanSection 是恢复预览：先说清楚会改什么，再让用户决定。
func (a *app) backupPlanSection(c *ui.Context, view backupView) {
	t := c.Theme()
	plan := view.plan
	settingsCardGroup(c, "恢复预览", func() {
		ui.Text(c, plan.Source).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		if plan.DeviceName != "" {
			ui.Text(c, "来自 "+plan.DeviceName).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
		ui.Text(c, fmt.Sprintf("新增 %d · 删除 %d · 修改 %d · 设置变更 %v · 密码变更 %d",
			len(plan.Added), len(plan.Removed), len(plan.Changed), plan.SettingsChanged, plan.SecretsChanged)).
			Font("monospace").FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		for _, item := range plan.Added {
			ui.Text(c, "新增 "+item.Name).FontSize(fontSizeMeta)
		}
		for _, item := range plan.Removed {
			ui.Text(c, "删除 "+item.Name).FontSize(fontSizeMeta).TextColor(t.Danger)
		}
		for _, item := range plan.Changed {
			ui.Text(c, "修改 "+item.Name).FontSize(fontSizeMeta)
		}
		for _, conflict := range plan.Conflicts {
			ui.Text(c, "冲突："+conflict.Detail).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		}
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, "确认恢复").FontSize(fontSizeMeta).Clicked() {
				a.backupApplyAction()
			}
			if ui.Button(c, "取消").FontSize(fontSizeMeta).Clicked() {
				a.backupCancelPlan()
			}
		})
	})
}

func humanSize(size int64) string {
	switch {
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(size)/(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}

// applyBackupSettings 把草稿落盘：地址与账号进配置，密码与口令进凭据库。
//
// 它是「测试通过之后」的那一步，界面上的保存按钮走 verifyAndSaveBackup。
func (a *app) applyBackupSettings() {
	p := &a.backupPanel
	p.mu.Lock()
	settings := a.cfg.Settings
	settings.BackupEndpoint = strings.TrimSpace(p.endpoint)
	settings.BackupUser = strings.TrimSpace(p.user)
	settings.BackupRemoteDir = strings.TrimSpace(p.remoteDir)
	password := p.password
	passphrase := strings.TrimSpace(p.passphrase)
	remember := p.remember
	autoSync := p.autoSync
	p.mu.Unlock()

	_ = a.store.SetSecret(secretBackupPassword, password)
	if remember {
		_ = a.store.SetSecret(secretBackupPassphrase, passphrase)
	} else {
		_ = a.store.SetSecret(secretBackupPassphrase, "")
	}
	if _, err := a.commitConfig(func(next *model.Config) error {
		next.Settings.BackupEndpoint = settings.BackupEndpoint
		next.Settings.BackupUser = settings.BackupUser
		next.Settings.BackupRemoteDir = settings.BackupRemoteDir
		next.Settings.BackupAutoSync = autoSync
		return nil
	}); err != nil {
		p.mu.Lock()
		p.failure = "保存备份设置失败：" + err.Error()
		p.mu.Unlock()
		return
	}
	// 地址或账号变了，下一次操作要重建客户端。
	p.mu.Lock()
	p.svc = nil
	p.svcKey = ""
	p.mu.Unlock()
}

// runOnUI 在界面线程执行 fn；测试里没有窗口就直接跑。
func (a *app) runOnUI(fn func()) {
	if a.win == nil {
		fn()
		return
	}
	a.win.Update(fn)
}

// verifyAndSaveBackup 先测连接，通过了才落盘。
//
// 地址、账号、密码只要有一项不对，用户就该停在原地看到原因，而不是存下一个
// 永远同步不了的配置。
func (a *app) verifyAndSaveBackup() {
	p := &a.backupPanel
	p.mu.Lock()
	if p.testing {
		p.mu.Unlock()
		return
	}
	p.testing = true
	endpoint := strings.TrimSpace(p.endpoint)
	user := strings.TrimSpace(p.user)
	password := p.password
	dir := strings.TrimSpace(p.remoteDir)
	p.failure = ""
	p.message = "正在测试连接…"
	p.mu.Unlock()

	if password == "" {
		if value, err := a.store.Secret(secretBackupPassword); err == nil {
			password = value
		}
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		message, failure := "", ""
		client, err := backup.NewWebDAV(backup.WebDAVConfig{Endpoint: endpoint, Username: user,
			Password: password, Dir: dir})
		if err != nil {
			failure = err.Error()
		} else if err := client.Test(ctx); err != nil {
			failure = err.Error()
		} else {
			message = "连接测试通过，配置已保存"
		}
		a.runOnUI(func() {
			// 先落盘再清 testing：界面（和用例）看到「不在测试中」时，
			// 配置必须已经写完，否则会读到还没保存的中间态。
			if failure == "" {
				p.mu.Lock()
				p.failure = ""
				p.mu.Unlock()
				a.applyBackupSettings()
				p.mu.Lock()
				failure = p.failure
				p.mu.Unlock()
			}
			p.mu.Lock()
			p.testing = false
			p.failure = failure
			p.message = message
			p.mu.Unlock()
		})
	}()
}

func (a *app) backupLocalAction() {
	passphrase := a.backupPassphrase()
	if passphrase == "" {
		a.setBackupFailure("请先设置备份口令")
		return
	}
	a.backupRun("正在生成本地备份…", func(ctx context.Context, svc *backup.Service) (string, error) {
		result, err := svc.BackupLocal(passphrase)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("已生成本地备份 %s（%s）", result.Name, humanSize(int64(result.Size))), nil
	})
}

func (a *app) backupSyncAction(force bool) {
	passphrase := a.backupPassphrase()
	if passphrase == "" {
		a.setBackupFailure("请先设置备份口令")
		return
	}
	if a.viewBackup().endpoint == "" {
		a.setBackupFailure("请先填写 WebDAV 地址")
		return
	}
	a.backupRun("正在同步…", func(ctx context.Context, svc *backup.Service) (string, error) {
		result, err := svc.Sync(ctx, passphrase, force)
		if err != nil {
			return "", err
		}
		message := result.Message
		if message == "" {
			message = fmt.Sprintf("同步完成：上传 %v，新增 %d，删除 %d，修改 %d",
				result.Uploaded, result.Added, result.Removed, result.Changed)
		}
		if len(result.Conflicts) > 0 {
			message += fmt.Sprintf("；%d 条冲突已保留两份", len(result.Conflicts))
		}
		return message, nil
	})
}

func (a *app) backupPreviewRemoteAction() {
	passphrase := a.backupPassphrase()
	if passphrase == "" {
		a.setBackupFailure("请先设置备份口令")
		return
	}
	a.backupRun("正在读取远端备份…", func(ctx context.Context, svc *backup.Service) (string, error) {
		plan, err := svc.PreviewRemote(ctx, passphrase)
		if err != nil {
			return "", err
		}
		p := &a.backupPanel
		p.mu.Lock()
		p.plan = &plan
		p.mu.Unlock()
		return "已生成恢复预览，确认后才会改动本机配置", nil
	})
}

func (a *app) backupPreviewSnapshotAction(name string) {
	passphrase := a.backupPassphrase()
	if passphrase == "" {
		a.setBackupFailure("请先设置备份口令")
		return
	}
	a.backupRun("正在读取本地备份…", func(ctx context.Context, svc *backup.Service) (string, error) {
		plan, err := svc.PreviewSnapshot(passphrase, name)
		if err != nil {
			return "", err
		}
		p := &a.backupPanel
		p.mu.Lock()
		p.plan = &plan
		p.mu.Unlock()
		return "已生成恢复预览，确认后才会改动本机配置", nil
	})
}

func (a *app) backupApplyAction() {
	passphrase := a.backupPassphrase()
	p := &a.backupPanel
	p.mu.Lock()
	plan := p.plan
	p.mu.Unlock()
	if plan == nil {
		return
	}
	a.backupRun("正在恢复…", func(ctx context.Context, svc *backup.Service) (string, error) {
		saved, err := svc.Apply(passphrase, *plan)
		if err != nil {
			return "", err
		}
		p.mu.Lock()
		p.plan = nil
		p.mu.Unlock()
		// 后台改了配置，让 UI 线程重读 Store 再渲染。
		a.requestConfigReload()
		return fmt.Sprintf("恢复完成，改动前已留下保护性备份 %s", saved.Name), nil
	})
}

func (a *app) backupCancelPlan() {
	p := &a.backupPanel
	p.mu.Lock()
	p.plan = nil
	p.message = "已取消恢复"
	p.mu.Unlock()
}

func (a *app) backupRefreshAction() {
	a.backupRun("正在刷新…", func(ctx context.Context, svc *backup.Service) (string, error) {
		return "状态已刷新", nil
	})
}

func (a *app) setBackupFailure(message string) {
	p := &a.backupPanel
	p.mu.Lock()
	p.failure = message
	p.mu.Unlock()
}

// BackupStartDelay 是启动后第一次自动同步的等待时间：等网络与界面都稳下来。
// 变量是为了让测试能把它调短。
var BackupStartDelay = 30 * time.Second

// BackupDebounce 是「改完配置后多久推一次」。可被测试改成更短的值。
var BackupDebounce = 5 * time.Minute

// markBackupDirty 在配置写成功后调用：只记一个信号，不阻塞写路径。
func (a *app) markBackupDirty() {
	p := &a.backupPanel
	p.mu.Lock()
	ch := p.dirty
	p.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

// startBackupScheduler 管两个时机：启动后 30 秒同步一次，以及改完配置后
// 静默 5 分钟再推一次。只在用户打开自动同步、记住了口令、填了地址时才动作。
func (a *app) startBackupScheduler() {
	p := &a.backupPanel
	p.mu.Lock()
	if p.dirty == nil {
		p.dirty = make(chan struct{}, 1)
	}
	dirty := p.dirty
	p.mu.Unlock()

	go func() {
		select {
		case <-a.tickersStop:
			return
		case <-time.After(BackupStartDelay):
		}
		a.backupAutoSync()

		timer := time.NewTimer(time.Hour)
		if !timer.Stop() {
			<-timer.C
		}
		defer timer.Stop()
		for {
			select {
			case <-a.tickersStop:
				return
			case <-dirty:
				// 防抖：每次改动都重置计时，安静满 BackupDebounce 才推。
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(BackupDebounce)
			case <-timer.C:
				a.backupAutoSync()
			}
		}
	}()
}

// backupAutoSync 静默同步一次：条件不满足就什么也不做。
func (a *app) backupAutoSync() {
	settings := a.configForBackground().Settings
	if !settings.BackupAutoSync || strings.TrimSpace(settings.BackupEndpoint) == "" {
		return
	}
	if a.backupPassphrase() == "" {
		return
	}
	a.backupSyncAction(false)
}
