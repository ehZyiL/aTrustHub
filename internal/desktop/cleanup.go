package desktop

import (
	"context"
	"errors"
	"runtime"

	cleanupclient "github.com/ehzyil/connect-hub/internal/cleanup/client"
	"github.com/ehzyil/connect-hub/internal/cleanup/contract"
	"github.com/ehzyil/connect-hub/internal/components"
	"github.com/mythologyli/zju-connect/hublicense"
)

type cleanupState struct {
	task         *cleanupclient.TaskController
	view         cleanupclient.Snapshot // Below this line: UI-thread owned.
	busy         bool
	selected     map[string]bool
	scanDir      string
	confirm      string
	backupID     string
	visible      bool
	recoveryOpen bool
}

func supportsCleanup() bool { return runtime.GOOS == "windows" }

func (a *app) startCleanup(request contract.Request) {
	s := &a.cleanup
	if s.busy || a.quitRequested.Load() {
		return
	}
	requiresLicense := contract.RequiresLicense(request.Operation)
	if requiresLicense && !a.desktopFeatureAllowed("cleanup.run") {
		s.view.Component.Detail = "当前许可无法扫描或清理残留。请联系管理员开通，再到「桌面授权」点「检查授权」。"
		return
	}
	taskContext := context.Background()
	if a.desktopAuth != nil && requiresLicense {
		var err error
		taskContext, err = a.desktopComponentContext(taskContext)
		if err != nil {
			s.view.Component.Detail = "桌面许可当前不可用"
			return
		}
	}
	if (request.Operation == contract.Apply || request.Operation == contract.Restore) && a.hasActiveWork() {
		s.view.Component.Detail = "请先断开 VPN 并关闭网络接管，再执行清理或恢复"
		return
	}
	if s.task == nil {
		options := cleanupclient.Options{DataDir: a.dir}
		// 注意两层条件不要合并：client.Run 用 SignLicense != nil 判断「这个任务需要许可」，
		// LicenseAllowed 只负责在任务进行中决定还能不能续租。
		// desktopAuth == nil 是开发/未嵌入授权配置的构建，此时任务按无许可运行。
		if a.desktopAuth != nil {
			options.LicenseAllowed = func() bool { return a.desktopFeatureAllowed("cleanup.run") }
			options.SignLicense = func(ctx context.Context, challenge hublicense.Challenge, feature string) (hublicense.Proof, error) {
				if err := ctx.Err(); err != nil {
					return hublicense.Proof{}, err
				}
				run := a.desktopAuth.live.Load()
				if run == nil || !options.LicenseAllowed() {
					return hublicense.Proof{}, errors.New("桌面许可当前不可用")
				}
				proof, _, err := run.SignComponent(challenge, feature)
				return proof, err
			}
		}
		s.task = cleanupclient.NewTaskController(cleanupclient.New(options), a.invalidateCoalesced)
	}
	if request.Operation == contract.Apply {
		request.ScanDir = s.scanDir
		for id, v := range s.selected {
			if v {
				request.Selected = append(request.Selected, id)
			}
		}
		if len(request.Selected) == 0 {
			s.view.Component.Detail = "请先选择要清理的条目"
			return
		}
	}
	if request.Operation != contract.Apply && s.scanDir != "" {
		_ = cleanupclient.Discard(s.scanDir)
		s.scanDir = ""
	}
	if !s.task.Start(taskContext, request) {
		return
	}
	s.busy = true
	s.selected = nil
	s.view = cleanupclient.Snapshot{Operation: request.Operation, Component: components.Snapshot{Availability: components.Ready, State: components.Starting, Detail: "正在启动清理组件"}}
}

func (a *app) drainCleanup() {
	s := &a.cleanup
	var next *cleanupclient.Snapshot
	if s.task != nil {
		next = s.task.Drain()
	}
	if next != nil {
		s.view = *next
		if next.Done {
			s.busy = false
			if s.scanDir != "" {
				_ = cleanupclient.Discard(s.scanDir)
				s.scanDir = ""
			}
			if next.Operation == contract.Scan && next.Result.Outcome == "complete" {
				s.scanDir = next.TaskDir
				s.selected = make(map[string]bool, len(next.Findings))
				for _, f := range next.Findings {
					s.selected[f.ID] = f.Selected
				}
			}
		}
	}
	visible := s.recoveryOpen || a.settings.open && a.settings.section == settingMaintenance
	if !visible {
		if s.busy && (s.view.Operation == contract.Scan || s.view.Operation == contract.List) {
			a.cancelCleanup()
		}
		if !s.busy {
			a.releaseCleanupDetails()
		}
	}
	s.visible = visible
}

func (a *app) releaseCleanupDetails() {
	s := &a.cleanup
	s.view.Findings = nil
	s.view.Installed = nil
	s.view.Backups = nil
	s.view.Logs = nil
	s.selected = nil
	s.confirm = ""
	if s.scanDir != "" {
		_ = cleanupclient.Discard(s.scanDir)
		s.scanDir = ""
	}
}

func (a *app) cancelCleanup() {
	if a.cleanup.task != nil {
		a.cleanup.task.Cancel()
	}
}

func (a *app) shutdownCleanup() {
	s := &a.cleanup
	if s.task == nil {
		s.task = cleanupclient.NewTaskController(nil, nil)
	}
	s.task.Close()
	// An active component owns its directory until it exits. If Hub itself
	// crashes its lease expires and it stops at the same safe checkpoint.
	if !s.busy {
		a.releaseCleanupDetails()
	}
}
