package backup

import (
	"sort"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
)

// Body 是密文里的内容：设备信息、版本号，以及可移植的负载。
type Body struct {
	Schema     int     `json:"schema"`
	Rev        int64   `json:"rev"`
	DeviceID   string  `json:"deviceId"`
	DeviceName string  `json:"deviceName"`
	UpdatedAt  int64   `json:"updatedAt"`
	Payload    Payload `json:"payload"`
}

// Payload 是真正要在设备间搬的东西。
//
// Meta 记录每个接入点最后一次被谁改过，Tombstones 记录删除。没有它们，
// 一端删掉接入点后另一端的旧副本会在下一次同步里把它复活。
type Payload struct {
	Settings   model.Settings      `json:"settings"`
	Points     []model.AccessPoint `json:"points"`
	Secrets    map[string]string   `json:"secrets,omitempty"`
	Meta       map[string]int64    `json:"meta,omitempty"`
	Tombstones map[string]int64    `json:"tombstones,omitempty"`
	SettingsAt int64               `json:"settingsAt,omitempty"`
	SecretsAt  int64               `json:"secretsAt,omitempty"`
	Conflicts  []Conflict          `json:"conflicts,omitempty"`
	// Origin 是写这份包的设备名，冲突副本会带上它，方便用户认出是哪台机器。
	Origin string `json:"origin,omitempty"`
}

// Conflict 是一条没有自动合并掉的修改，恢复/同步后在界面上列出来。
type Conflict struct {
	Kind   string `json:"kind"`
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Device string `json:"device,omitempty"`
	Detail string `json:"detail,omitempty"`
	At     int64  `json:"at,omitempty"`
}

// DeviceLocalSettings 把只属于本机的字段清空，用来比较「设置有没有被改过」。
// 不清空的话，每台机器的监听地址都不同，会被判成永远在冲突。
func DeviceLocalSettings(s model.Settings) model.Settings {
	s.ListenHost = ""
	s.AggregatePort = 0
	s.SecretStore = ""
	s.CaptureMode = ""
	s.TunEnabled = false
	s.TunPointID = ""
	s.HideDock = false
	s.QuitOnClose = false
	s.BackupEndpoint = ""
	s.BackupUser = ""
	s.BackupRemoteDir = ""
	s.BackupAutoSync = false
	return s
}

// KeepDeviceLocal 把本机的设备相关字段盖回到即将生效的设置上。
func KeepDeviceLocal(incoming, local model.Settings) model.Settings {
	incoming.ListenHost = local.ListenHost
	incoming.AggregatePort = local.AggregatePort
	incoming.SecretStore = local.SecretStore
	incoming.CaptureMode = local.CaptureMode
	incoming.TunEnabled = local.TunEnabled
	incoming.TunPointID = local.TunPointID
	incoming.HideDock = local.HideDock
	incoming.QuitOnClose = local.QuitOnClose
	incoming.BackupEndpoint = local.BackupEndpoint
	incoming.BackupUser = local.BackupUser
	incoming.BackupRemoteDir = local.BackupRemoteDir
	incoming.BackupAutoSync = local.BackupAutoSync
	return incoming
}

// Config 把负载还原成一份完整配置，设备本地字段由调用方再盖回去。
func (p Payload) Config() model.Config {
	return model.Config{
		Version:  model.CurrentVersion,
		Settings: p.Settings,
		Points:   append([]model.AccessPoint(nil), p.Points...),
	}
}

// Point 按 ID 找接入点。
func (p Payload) Point(id string) (model.AccessPoint, bool) {
	for _, point := range p.Points {
		if point.ID == id {
			return point, true
		}
	}
	return model.AccessPoint{}, false
}

// PointIDs 返回排好序的接入点 ID，便于稳定比较与测试。
func (p Payload) PointIDs() []string {
	ids := make([]string, 0, len(p.Points))
	for _, point := range p.Points {
		ids = append(ids, point.ID)
	}
	sort.Strings(ids)
	return ids
}

// Updated 是这份负载里最新的一次修改时间。
func (p Payload) Updated() int64 {
	newest := p.SettingsAt
	if p.SecretsAt > newest {
		newest = p.SecretsAt
	}
	for _, at := range p.Meta {
		if at > newest {
			newest = at
		}
	}
	for _, at := range p.Tombstones {
		if at > newest {
			newest = at
		}
	}
	return newest
}

// Clone 深拷贝一份，合并时避免改到入参。
func (p Payload) Clone() Payload {
	out := p
	out.Points = append([]model.AccessPoint(nil), p.Points...)
	out.Secrets = cloneStrings(p.Secrets)
	out.Meta = cloneMap(p.Meta)
	out.Tombstones = cloneMap(p.Tombstones)
	out.Conflicts = append([]Conflict(nil), p.Conflicts...)
	return out
}

func cloneMap(in map[string]int64) map[string]int64 {
	if in == nil {
		return map[string]int64{}
	}
	out := make(map[string]int64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneStrings(in map[string]string) map[string]string {
	if in == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// now 是唯一的时间来源，测试里可以替换。
var now = func() int64 { return time.Now().UnixMilli() }
