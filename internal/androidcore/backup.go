package androidcore

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ehzyil/connect-hub/internal/backup"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
)

// Android 上的备份同步。
//
// 手机上的密钥策略是「host 持有、按次下发」（见 OpenShareSecrets），
// core 不持久化任何口令：备份口令与 WebDAV 密码都由界面每次操作时带上来。

// BackupSnapshot 是给 Kotlin 看的备份状态，跟着 state_poll 一起下发。
type BackupSnapshot struct {
	Configured bool              `json:"configured"`
	Endpoint   string            `json:"endpoint,omitempty"`
	User       string            `json:"user,omitempty"`
	RemoteDir  string            `json:"remoteDir,omitempty"`
	Busy       bool              `json:"busy"`
	Message    string            `json:"message,omitempty"`
	Failure    string            `json:"failure,omitempty"`
	Rev        int64             `json:"rev"`
	LastSyncAt int64             `json:"lastSyncAt"`
	Points     int               `json:"points"`
	Conflicts  int               `json:"conflicts"`
	Snapshots  []backup.Snapshot `json:"snapshots,omitempty"`
	Plan       *backup.Plan      `json:"plan,omitempty"`
	PlanName   string            `json:"planName,omitempty"`
}

// backupRunner owns the service instance and the in-flight operation.
//
// 同步要联网，可能超过一次请求的预算，所以真正的活儿在后台跑，
// 界面靠 state_poll 读这里的进展。
type backupRunner struct {
	mu        sync.Mutex
	st        *store.Store
	dir       string
	device    string
	busy      bool
	message   string
	failure   string
	plan      *backup.Plan
	planName  string
	status    backup.Status
	snapshots []backup.Snapshot
}

func newBackupRunner(st *store.Store, dir, device string) *backupRunner {
	runner := &backupRunner{st: st, dir: dir, device: strings.TrimSpace(device)}
	if runner.device == "" {
		runner.device = "Android"
	}
	return runner
}

// service 用当前配置 + 本次请求带来的 WebDAV 密码构造服务。
//
// 不缓存：密码按次下发，缓存会把上一次的密码留在内存里。
func (r *backupRunner) service(password string) (*backup.Service, error) {
	cfg := r.st.Config()
	return backup.NewService(r.st, backup.Options{DataDir: r.dir, DeviceName: r.device,
		WebDAV: backup.WebDAVConfig{Endpoint: cfg.Settings.BackupEndpoint, Username: cfg.Settings.BackupUser,
			Password: password, Dir: cfg.Settings.BackupRemoteDir}})
}

// setFailure 把最近一次失败原因写进状态，界面直接显示。
func (r *backupRunner) setFailure(message string) {
	r.mu.Lock()
	r.failure = message
	r.mu.Unlock()
}

// commitSettings 改配置并落盘。并发写入时重试到拿到当前 revision。
func (r *backupRunner) commitSettings(edit func(*model.Config)) error {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		_, revision := r.st.ConfigSnapshot()
		_, _, err := r.st.Commit(revision, func(cfg *model.Config) error {
			edit(cfg)
			return nil
		})
		if err == nil {
			return nil
		}
		lastErr = err
		if !errors.Is(err, store.ErrConfigConflict) {
			return err
		}
	}
	return lastErr
}

// refresh 重新读一次状态与本地备份列表。
func (r *backupRunner) refresh() {
	service, err := r.service("")
	if err != nil {
		r.mu.Lock()
		r.failure = err.Error()
		r.mu.Unlock()
		return
	}
	status := service.Status()
	items, _ := service.Snapshots().List()
	r.mu.Lock()
	r.status = status
	r.snapshots = items
	r.mu.Unlock()
}

// snapshot 给 state_poll 用。
func (r *backupRunner) snapshot() BackupSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	cfg := r.st.Config()
	out := BackupSnapshot{Configured: strings.TrimSpace(cfg.Settings.BackupEndpoint) != "",
		Endpoint: cfg.Settings.BackupEndpoint, User: cfg.Settings.BackupUser,
		RemoteDir: cfg.Settings.BackupRemoteDir, Busy: r.busy, Message: r.message,
		Failure: r.failure, Rev: r.status.Rev, LastSyncAt: r.status.LastSyncAt,
		Points: r.status.Points, Conflicts: r.status.Conflicts,
		Snapshots: append([]backup.Snapshot(nil), r.snapshots...), Plan: r.plan, PlanName: r.planName}
	return out
}

// start 在后台跑一次操作，失败只记在状态里。
func (r *backupRunner) start(password, label string, fn func(ctx context.Context, svc *backup.Service) (string, error)) {
	r.mu.Lock()
	if r.busy {
		r.mu.Unlock()
		return
	}
	r.busy = true
	r.message = label
	r.failure = ""
	r.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		message, failure := "", ""
		service, err := r.service(password)
		if err != nil {
			failure = err.Error()
		} else if result, err := fn(ctx, service); err != nil {
			failure = err.Error()
		} else {
			message = result
		}
		r.mu.Lock()
		r.busy = false
		r.message = message
		r.failure = failure
		r.mu.Unlock()
		r.refresh()
	}()
}

// backupCommand 处理 backup.* 操作。
func backupCommand(ctx context.Context, request coreipc.Message, runner *backupRunner) (any, error, bool) {
	if runner == nil {
		return nil, &coreipc.Fault{Code: "backup_unavailable"}, true
	}
	switch request.Operation {
	case "backup.configure":
		var input struct {
			Endpoint string `json:"endpoint"`
			User     string `json:"user"`
			Password string `json:"password"`
			Dir      string `json:"dir"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, coreipc.ErrProtocol, false
		}
		// 先测连接：连不上、写不进、读不回都不许保存。
		client, err := backup.NewWebDAV(backup.WebDAVConfig{Endpoint: strings.TrimSpace(input.Endpoint),
			Username: strings.TrimSpace(input.User), Password: input.Password,
			Dir: strings.TrimSpace(input.Dir)})
		if err != nil {
			runner.setFailure(err.Error())
			return nil, &coreipc.Fault{Code: "backup_test_failed", Detail: err.Error()}, false
		}
		if err := client.Test(ctx); err != nil {
			runner.setFailure(err.Error())
			return nil, &coreipc.Fault{Code: "backup_test_failed", Detail: err.Error()}, false
		}
		runner.setFailure("")
		// store.Update 只改内存，必须走 Commit 才会落盘；否则 core 重启后
		// 远端配置就没了。
		if err := runner.commitSettings(func(cfg *model.Config) {
			cfg.Settings.BackupEndpoint = strings.TrimSpace(input.Endpoint)
			cfg.Settings.BackupUser = strings.TrimSpace(input.User)
			cfg.Settings.BackupRemoteDir = strings.TrimSpace(input.Dir)
		}); err != nil {
			return nil, &coreipc.Fault{Code: "backup_configure_failed", Detail: err.Error()}, false
		}
		runner.refresh()
		return map[string]any{"backup": runner.snapshot()}, nil, false
	case "backup.local":
		var input struct {
			Passphrase string `json:"passphrase"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, coreipc.ErrProtocol, false
		}
		passphrase := strings.TrimSpace(input.Passphrase)
		if passphrase == "" {
			return nil, &coreipc.Fault{Code: "backup_passphrase_required"}, false
		}
		service, err := runner.service("")
		if err != nil {
			return nil, &coreipc.Fault{Code: "backup_unavailable"}, false
		}
		result, err := service.BackupLocal(passphrase)
		if err != nil {
			return nil, &coreipc.Fault{Code: "backup_local_failed", Detail: err.Error()}, false
		}
		runner.refresh()
		return map[string]any{"name": result.Name, "size": result.Size,
			"backup": runner.snapshot()}, nil, false
	case "backup.sync":
		var input struct {
			Passphrase string `json:"passphrase"`
			Password   string `json:"password"`
			Force      bool   `json:"force"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, coreipc.ErrProtocol, false
		}
		passphrase := strings.TrimSpace(input.Passphrase)
		if passphrase == "" {
			return nil, &coreipc.Fault{Code: "backup_passphrase_required"}, false
		}
		if strings.TrimSpace(runner.st.Config().Settings.BackupEndpoint) == "" {
			return nil, &coreipc.Fault{Code: "backup_not_configured"}, false
		}
		runner.start(input.Password, "正在同步…", func(ctx context.Context, svc *backup.Service) (string, error) {
			result, err := svc.Sync(ctx, passphrase, input.Force)
			if err != nil {
				return "", err
			}
			message := result.Message
			if message == "" {
				message = "同步完成"
			}
			if len(result.Conflicts) > 0 {
				message += "；有冲突已保留两份"
			}
			return message, nil
		})
		return map[string]any{"backup": runner.snapshot()}, nil, false
	case "backup.preview":
		var input struct {
			Passphrase string `json:"passphrase"`
			Password   string `json:"password"`
			Snapshot   string `json:"snapshot"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, coreipc.ErrProtocol, false
		}
		passphrase := strings.TrimSpace(input.Passphrase)
		if passphrase == "" {
			return nil, &coreipc.Fault{Code: "backup_passphrase_required"}, false
		}
		name := strings.TrimSpace(input.Snapshot)
		runner.start(input.Password, "正在读取备份…", func(ctx context.Context, svc *backup.Service) (string, error) {
			var plan backup.Plan
			var err error
			if name == "" {
				plan, err = svc.PreviewRemote(ctx, passphrase)
			} else {
				plan, err = svc.PreviewSnapshot(passphrase, name)
			}
			if err != nil {
				return "", err
			}
			runner.mu.Lock()
			runner.plan = &plan
			runner.planName = name
			runner.mu.Unlock()
			return "已生成恢复预览，确认后才会改动本机配置", nil
		})
		return map[string]any{"backup": runner.snapshot()}, nil, false
	case "backup.apply":
		var input struct {
			Passphrase string `json:"passphrase"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, coreipc.ErrProtocol, false
		}
		passphrase := strings.TrimSpace(input.Passphrase)
		runner.mu.Lock()
		plan := runner.plan
		runner.mu.Unlock()
		if plan == nil {
			return nil, &coreipc.Fault{Code: "backup_no_plan"}, false
		}
		service, err := runner.service("")
		if err != nil {
			return nil, &coreipc.Fault{Code: "backup_unavailable"}, false
		}
		saved, err := service.Apply(passphrase, *plan)
		if err != nil {
			return nil, &coreipc.Fault{Code: "backup_apply_failed", Detail: err.Error()}, false
		}
		runner.mu.Lock()
		runner.plan = nil
		runner.planName = ""
		runner.message = "恢复完成，改动前已留下保护性备份 " + saved.Name
		runner.failure = ""
		runner.mu.Unlock()
		runner.refresh()
		return map[string]any{"backup": runner.snapshot()}, nil, false
	case "backup.cancel":
		runner.mu.Lock()
		runner.plan = nil
		runner.planName = ""
		runner.message = "已取消恢复"
		runner.mu.Unlock()
		return map[string]any{"backup": runner.snapshot()}, nil, false
	}
	return nil, coreipc.ErrProtocol, false
}

// deviceName 是写进备份包的设备名。手机上 os.Hostname 只会给 localhost，
// 用型号更容易让用户在冲突副本里认出是哪台机器。
func deviceName() string {
	if name := strings.TrimSpace(os.Getenv("CONNECT_HUB_DEVICE_NAME")); name != "" {
		return name
	}
	if data, err := os.ReadFile("/proc/sys/kernel/hostname"); err == nil {
		if name := strings.TrimSpace(string(data)); name != "" && name != "localhost" {
			return name
		}
	}
	return "Android"
}
