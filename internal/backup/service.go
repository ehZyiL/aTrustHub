package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"crypto/rand"

	"github.com/ehzyil/connect-hub/internal/model"
)

const (
	// MainFile 是设备间同步用的主文件。
	MainFile = "connect-hub.enc.json"
	// RotationPrefix 是远端滚动备份的文件名前缀。
	RotationPrefix = "backup-"
	rotationFormat = "20060102-150405"
	// RemoteKeep 是远端滚动备份保留的份数。
	RemoteKeep = 20
	// stateFile 记同步基线，不进备份包本身。
	stateFile  = "backup-state.json"
	pwPrefix   = "pw:"
	totpPrefix = "totp:"
)

// LocalStore 是编排层需要的配置与密钥访问能力。*store.Store 直接满足。
type LocalStore interface {
	Dir() string
	Config() model.Config
	ConfigSnapshot() (model.Config, uint64)
	Commit(expected uint64, fn func(*model.Config) error) (model.Config, uint64, error)
	Password(id string) (string, error)
	SetPassword(id, cred string) error
	TOTP(id string) (string, error)
	SetTOTP(id, secret string) error
	DeleteSecrets(id string) error
}

// Options 是新建服务时的参数。
type Options struct {
	// DataDir 是数据目录，本地备份和同步基线都放这里。
	DataDir string
	// DeviceName 会写进包和冲突副本名，方便用户认出是哪台机器。
	DeviceName string
	// WebDAV 为空表示只做本地备份。
	WebDAV WebDAVConfig
}

// Service 串起信封、合并、WebDAV 与本地滚动备份。
type Service struct {
	store    LocalStore
	dataDir  string
	device   string
	deviceID string
	webdav   *WebDAV

	statePath string
}

// Status 是给界面看的同步状态。
type Status struct {
	DeviceID   string `json:"deviceId,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
	Rev        int64  `json:"rev"`
	LastSyncAt int64  `json:"lastSyncAt,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	Points     int    `json:"points"`
	Conflicts  int    `json:"conflicts"`
	Remote     string `json:"remote,omitempty"`
	Snapshots  int    `json:"snapshots"`
}

type persistedState struct {
	DeviceID   string  `json:"deviceId"`
	DeviceName string  `json:"deviceName"`
	Rev        int64   `json:"rev"`
	LastSyncAt int64   `json:"lastSyncAt,omitempty"`
	LastError  string  `json:"lastError,omitempty"`
	RemoteETag string  `json:"remoteETag,omitempty"`
	Base       Payload `json:"base"`
}

// NewService 打开（或初始化）同步状态。
func NewService(local LocalStore, options Options) (*Service, error) {
	if local == nil {
		return nil, errors.New("缺少本地配置存储")
	}
	dataDir := options.DataDir
	if dataDir == "" {
		dataDir = local.Dir()
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	service := &Service{
		store:     local,
		dataDir:   dataDir,
		device:    strings.TrimSpace(options.DeviceName),
		statePath: filepath.Join(dataDir, stateFile),
	}
	if service.device == "" {
		service.device = defaultDeviceName()
	}
	if options.WebDAV.Endpoint != "" {
		client, err := NewWebDAV(options.WebDAV)
		if err != nil {
			return nil, err
		}
		service.webdav = client
	}
	state, err := service.loadState()
	if err != nil {
		return nil, err
	}
	if state.DeviceID == "" {
		state.DeviceID = randomID()
	}
	if state.DeviceName == "" {
		state.DeviceName = service.device
	}
	service.deviceID = state.DeviceID
	service.device = state.DeviceName
	if err := service.saveState(state); err != nil {
		return nil, err
	}
	return service, nil
}

// SetWebDAV 换一台远端（界面里改完地址后调用）。
func (s *Service) SetWebDAV(cfg WebDAVConfig) error {
	if strings.TrimSpace(cfg.Endpoint) == "" {
		s.webdav = nil
		return nil
	}
	client, err := NewWebDAV(cfg)
	if err != nil {
		return err
	}
	s.webdav = client
	return nil
}

// WebDAV 返回当前远端客户端，未配置时为 nil。
func (s *Service) WebDAV() *WebDAV { return s.webdav }

// Snapshots 返回本地滚动备份目录。
func (s *Service) Snapshots() *Snapshots { return NewSnapshots(s.dataDir) }

// Status 汇总当前状态。
func (s *Service) Status() Status {
	state, err := s.loadState()
	status := Status{DeviceID: s.deviceID, DeviceName: s.device,
		Rev: state.Rev, LastSyncAt: state.LastSyncAt, LastError: state.LastError,
		Points: len(s.store.Config().Points), Conflicts: len(state.Base.Conflicts)}
	if err != nil {
		status.LastError = err.Error()
	}
	if s.webdav != nil {
		status.Remote = s.webdav.Endpoint() + s.webdav.Dir()
	}
	if items, err := s.Snapshots().List(); err == nil {
		status.Snapshots = len(items)
	}
	return status
}

func (s *Service) loadState() (persistedState, error) {
	var state persistedState
	data, err := os.ReadFile(s.statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return state, nil
		}
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		// 状态坏了不该阻止用户备份，重置成空基线，下次同步会走全新合并。
		return persistedState{}, nil
	}
	return state, nil
}

func (s *Service) saveState(state persistedState) error {
	state.DeviceName = s.device
	if state.DeviceID == "" {
		state.DeviceID = s.deviceID
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(s.dataDir, ".state-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.statePath)
}

// localPayload 把当前配置读成可移植负载，并把「相对上次同步改了什么」记进元数据。
//
// 这里不依赖 model 里的时间字段：拿当前配置和基线比，变了的就盖一个新时间戳。
func (s *Service) localPayload() Payload {
	state, _ := s.loadState()
	cfg := s.store.Config()
	at := now()

	payload := Payload{
		Settings:   cfg.Settings,
		Points:     append([]model.AccessPoint(nil), cfg.Points...),
		Secrets:    map[string]string{},
		Meta:       map[string]int64{},
		Tombstones: map[string]int64{},
		Origin:     s.device,
	}

	for _, point := range payload.Points {
		base, had := state.Base.Point(point.ID)
		if !had || !samePoint(base, point) {
			payload.Meta[point.ID] = at
			continue
		}
		payload.Meta[point.ID] = state.Base.Meta[point.ID]
		if payload.Meta[point.ID] == 0 {
			payload.Meta[point.ID] = at
		}
	}
	// 基线里有、现在没有的接入点，就是本机删掉的。
	for _, point := range state.Base.Points {
		if _, ok := payload.Point(point.ID); ok {
			continue
		}
		payload.Tombstones[point.ID] = at
	}
	for id, deletedAt := range state.Base.Tombstones {
		if _, ok := payload.Point(id); ok {
			// 又加回来了，删除标记让位。
			continue
		}
		payload.Tombstones[id] = maxInt64(deletedAt, payload.Tombstones[id])
	}

	if !settingsEqual(state.Base.Settings, cfg.Settings) {
		payload.SettingsAt = at
	} else {
		payload.SettingsAt = state.Base.SettingsAt
	}

	for _, point := range payload.Points {
		if cred, err := s.store.Password(point.ID); err == nil && cred != "" {
			payload.Secrets[pwPrefix+point.ID] = cred
		}
		if secret, err := s.store.TOTP(point.ID); err == nil && secret != "" {
			payload.Secrets[totpPrefix+point.ID] = secret
		}
	}
	if !sameSecrets(state.Base.Secrets, payload.Secrets) {
		payload.SecretsAt = at
	} else {
		payload.SecretsAt = state.Base.SecretsAt
	}
	return payload
}

// Snapshot 生成一份不含口令的当前负载，供界面显示统计。
func (s *Service) Snapshot() Payload { return s.localPayload() }

// BackupResult 是本地备份的结果。
type BackupResult struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Size      int    `json:"size"`
	Points    int    `json:"points"`
	Encrypted bool   `json:"encrypted"`
}

// BackupLocal 生成一份加密备份写到本地滚动目录。
func (s *Service) BackupLocal(passphrase string) (BackupResult, error) {
	payload := s.localPayload()
	state, _ := s.loadState()
	rev := state.Rev + 1
	body := Body{Rev: rev, DeviceID: s.deviceID, DeviceName: s.device, UpdatedAt: now(), Payload: payload}
	raw, _, err := Encrypt(passphrase, body)
	if err != nil {
		return BackupResult{}, err
	}
	name, err := s.Snapshots().Save(raw, time.Now())
	if err != nil {
		return BackupResult{}, err
	}
	state.Rev = rev
	if err := s.saveState(state); err != nil {
		return BackupResult{}, err
	}
	return BackupResult{Name: name, Path: filepath.Join(s.Snapshots().Dir(), name),
		Size: len(raw), Points: len(payload.Points), Encrypted: true}, nil
}

// SyncResult 是一次同步的结果。
type SyncResult struct {
	Uploaded  bool       `json:"uploaded"`
	Rev       int64      `json:"rev"`
	Added     int        `json:"added"`
	Removed   int        `json:"removed"`
	Changed   int        `json:"changed"`
	Conflicts []Conflict `json:"conflicts,omitempty"`
	Message   string     `json:"message,omitempty"`
}

// Sync 拉远端、三方合并、写回，并把合并结果落到本地。
//
// force 为真时跳过缩水保护（用户确认过大批删除）。
func (s *Service) Sync(ctx context.Context, passphrase string, force bool) (SyncResult, error) {
	if s.webdav == nil {
		return SyncResult{}, errors.New("还没有配置 WebDAV 地址")
	}
	if strings.TrimSpace(passphrase) == "" {
		return SyncResult{}, errors.New("请先设置备份口令")
	}
	state, err := s.loadState()
	if err != nil {
		return SyncResult{}, err
	}
	local := s.localPayload()

	remote, remoteEnv, err := s.fetchRemote(ctx, passphrase)
	if err != nil {
		return SyncResult{}, err
	}
	if remoteEnv == nil {
		// 远端还没有主文件，直接把本机内容播上去。
		rev := state.Rev + 1
		body := Body{Rev: rev, DeviceID: s.deviceID, DeviceName: s.device,
			UpdatedAt: now(), Payload: local}
		raw, _, err := Encrypt(passphrase, body)
		if err != nil {
			return SyncResult{}, err
		}
		if err := s.webdav.Put(ctx, MainFile, raw); err != nil {
			return SyncResult{}, err
		}
		state.Rev = rev
		state.Base = local
		state.LastSyncAt = now()
		state.LastError = ""
		state.RemoteETag = shortHash(raw)
		if err := s.saveState(state); err != nil {
			return SyncResult{}, err
		}
		return SyncResult{Uploaded: true, Rev: rev, Added: len(local.Points), Message: "已上传第一份配置"}, nil
	}

	merged, err := Merge(state.Base, local, remote, force)
	if err != nil {
		state.LastError = err.Error()
		_ = s.saveState(state)
		return SyncResult{}, err
	}

	// 合并结果和远端一致就不必再写一次。
	if samePayload(merged.Payload, remote) {
		if err := s.apply(merged.Payload); err != nil {
			return SyncResult{}, err
		}
		state.Base = merged.Payload
		state.Rev = remoteEnv.Rev
		state.LastSyncAt = now()
		state.LastError = ""
		if err := s.saveState(state); err != nil {
			return SyncResult{}, err
		}
		return SyncResult{Rev: remoteEnv.Rev, Conflicts: merged.Conflicts, Message: "已是最新"}, nil
	}

	rev := maxInt64(remoteEnv.Rev, state.Rev) + 1
	body := Body{Rev: rev, DeviceID: s.deviceID, DeviceName: s.device,
		UpdatedAt: now(), Payload: merged.Payload}
	raw, _, err := Encrypt(passphrase, body)
	if err != nil {
		return SyncResult{}, err
	}
	if err := s.webdav.Put(ctx, MainFile, raw); err != nil {
		return SyncResult{}, err
	}
	// 滚动留存一份，误同步时能回到上一步。
	_ = s.webdav.Put(ctx, RotationPrefix+time.Now().Format(rotationFormat)+snapshotExt, raw)
	_, _ = s.webdav.Prune(ctx, RotationPrefix, RemoteKeep)

	if err := s.apply(merged.Payload); err != nil {
		return SyncResult{}, err
	}
	state.Base = merged.Payload
	state.Rev = rev
	state.LastSyncAt = now()
	state.LastError = ""
	if err := s.saveState(state); err != nil {
		return SyncResult{}, err
	}
	return SyncResult{Uploaded: true, Rev: rev, Added: merged.Added, Removed: merged.Removed,
		Changed: merged.Changed, Conflicts: merged.Conflicts}, nil
}

func (s *Service) fetchRemote(ctx context.Context, passphrase string) (Payload, *Envelope, error) {
	got, err := s.webdav.Get(ctx, MainFile, "")
	if err != nil {
		return Payload{}, nil, err
	}
	if !got.Exists {
		return Payload{}, nil, nil
	}
	body, env, err := Decrypt(passphrase, got.Data)
	if err != nil {
		return Payload{}, nil, err
	}
	return body.Payload, &env, nil
}

// apply 把一份负载写进本地配置与密钥，设备本地字段保持本机原值。
func (s *Service) apply(payload Payload) error {
	cfg, revision := s.store.ConfigSnapshot()
	merged := payload.Config()
	merged.Version = cfg.Version
	merged.Settings = KeepDeviceLocal(merged.Settings, cfg.Settings)
	merged.LocalApps = cfg.LocalApps
	_, _, err := s.store.Commit(revision, func(next *model.Config) error {
		next.Settings = merged.Settings
		next.Points = merged.Points
		return nil
	})
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for key, value := range payload.Secrets {
		switch {
		case strings.HasPrefix(key, pwPrefix):
			id := strings.TrimPrefix(key, pwPrefix)
			if _, ok := payload.Point(id); !ok {
				continue
			}
			keep[id] = true
			if err := s.store.SetPassword(id, value); err != nil {
				return err
			}
		case strings.HasPrefix(key, totpPrefix):
			id := strings.TrimPrefix(key, totpPrefix)
			if _, ok := payload.Point(id); !ok {
				continue
			}
			if err := s.store.SetTOTP(id, value); err != nil {
				return err
			}
		}
	}
	// 被删掉的接入点，密钥也一起清掉，别在钥匙串里留垃圾。
	for _, point := range cfg.Points {
		if _, ok := payload.Point(point.ID); ok {
			continue
		}
		if err := s.store.DeleteSecrets(point.ID); err != nil {
			return err
		}
	}
	_ = keep
	return nil
}

// PointSummary 是恢复预览里的一条变化。
type PointSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Plan 是恢复预览：先看清要发生什么，再决定应用。
type Plan struct {
	Source          string         `json:"source"`
	Rev             int64          `json:"rev"`
	DeviceName      string         `json:"deviceName"`
	UpdatedAt       int64          `json:"updatedAt"`
	Added           []PointSummary `json:"added,omitempty"`
	Removed         []PointSummary `json:"removed,omitempty"`
	Changed         []PointSummary `json:"changed,omitempty"`
	SettingsChanged bool           `json:"settingsChanged"`
	SecretsChanged  int            `json:"secretsChanged"`
	Conflicts       []Conflict     `json:"conflicts,omitempty"`

	payload Payload
}

// PreviewRemote 下载远端主文件并算出恢复预览。
func (s *Service) PreviewRemote(ctx context.Context, passphrase string) (Plan, error) {
	if s.webdav == nil {
		return Plan{}, errors.New("还没有配置 WebDAV 地址")
	}
	got, err := s.webdav.Get(ctx, MainFile, "")
	if err != nil {
		return Plan{}, err
	}
	if !got.Exists {
		return Plan{}, errors.New("远端还没有备份")
	}
	return s.preview(passphrase, got.Data, "WebDAV · "+MainFile)
}

// PreviewSnapshot 解密一份本地备份并算出恢复预览。
func (s *Service) PreviewSnapshot(passphrase, name string) (Plan, error) {
	raw, err := s.Snapshots().Read(name)
	if err != nil {
		return Plan{}, err
	}
	return s.preview(passphrase, raw, "本地备份 · "+name)
}

func (s *Service) preview(passphrase string, raw []byte, source string) (Plan, error) {
	body, env, err := Decrypt(passphrase, raw)
	if err != nil {
		return Plan{}, err
	}
	local := s.localPayload()
	plan := Plan{Source: source, Rev: env.Rev, DeviceName: env.DeviceName,
		UpdatedAt: env.UpdatedAt, Conflicts: body.Payload.Conflicts, payload: body.Payload}

	for _, point := range body.Payload.Points {
		current, ok := local.Point(point.ID)
		if !ok {
			plan.Added = append(plan.Added, PointSummary{ID: point.ID, Name: point.Name})
			continue
		}
		if !samePoint(current, point) {
			plan.Changed = append(plan.Changed, PointSummary{ID: point.ID, Name: point.Name})
		}
	}
	for _, point := range local.Points {
		if _, ok := body.Payload.Point(point.ID); !ok {
			plan.Removed = append(plan.Removed, PointSummary{ID: point.ID, Name: point.Name})
		}
	}
	plan.SettingsChanged = !settingsEqual(DeviceLocalSettings(local.Settings),
		DeviceLocalSettings(body.Payload.Settings))
	if len(body.Payload.Secrets) > 0 {
		for key, value := range body.Payload.Secrets {
			if local.Secrets[key] != value {
				plan.SecretsChanged++
			}
		}
	}
	return plan, nil
}

// Apply 应用一份预览过的恢复计划。应用前会先做一次保护性本地备份。
func (s *Service) Apply(passphrase string, plan Plan) (BackupResult, error) {
	// 保护性备份：恢复出问题时还能回来。
	saved, err := s.BackupLocal(passphrase)
	if err != nil {
		return BackupResult{}, fmt.Errorf("恢复前的保护性备份失败：%w", err)
	}
	if err := s.apply(plan.payload); err != nil {
		return BackupResult{}, err
	}
	state, _ := s.loadState()
	state.Base = plan.payload
	state.Rev = maxInt64(state.Rev, plan.Rev)
	state.LastError = ""
	if err := s.saveState(state); err != nil {
		return BackupResult{}, err
	}
	return saved, nil
}

// ClearConflicts 清掉已处理的冲突记录。
func (s *Service) ClearConflicts() error {
	state, _ := s.loadState()
	state.Base.Conflicts = nil
	return s.saveState(state)
}

func settingsEqual(a, b model.Settings) bool {
	return sameJSON(DeviceLocalSettings(a), DeviceLocalSettings(b))
}

func sameSecrets(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}

func samePayload(a, b Payload) bool {
	return sameJSON(a, b)
}

func sameJSON(a, b any) bool {
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	if err != nil {
		return false
	}
	return string(left) == string(right)
}

func defaultDeviceName() string {
	if name, err := os.Hostname(); err == nil && strings.TrimSpace(name) != "" {
		return strings.TrimSpace(name)
	}
	return "Connect Hub"
}

func randomID() string {
	return shortHash([]byte(fmt.Sprintf("%d-%s", now(), randomSuffix())))[:16]
}

func randomSuffix() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", now())
	}
	return fmt.Sprintf("%x", buf)
}
