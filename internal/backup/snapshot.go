package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// LocalKeep 是滚动备份保留的份数。
const (
	LocalKeep    = 10
	DailyKeep    = 30
	snapshotExt  = ".enc.json"
	snapshotTime = "20060102T150405"
)

// Snapshot 是本地备份目录里的一份文件。
type Snapshot struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	Daily   bool      `json:"daily"`
}

// Snapshots 管理 <数据目录>/backups 下的滚动备份。
type Snapshots struct{ dir string }

// NewSnapshots 指向数据目录下的 backups 子目录。
func NewSnapshots(dataDir string) *Snapshots {
	return &Snapshots{dir: filepath.Join(dataDir, "backups")}
}

// Dir 返回备份目录的绝对路径。
func (s *Snapshots) Dir() string { return s.dir }

func (s *Snapshots) ensure() error {
	return os.MkdirAll(s.dir, 0o700)
}

// Save 原子写入一份备份并顺手做滚动清理。
//
// 先写临时文件再 rename：中途断电也不会留下一份读不出来的半截备份。
func (s *Snapshots) Save(data []byte, at time.Time) (string, error) {
	if err := s.ensure(); err != nil {
		return "", err
	}
	name := at.Format(snapshotTime) + snapshotExt
	target := filepath.Join(s.dir, name)
	temp, err := os.CreateTemp(s.dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return "", err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return "", err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return "", err
	}
	if err := temp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tempName, target); err != nil {
		return "", err
	}
	if _, err := s.Prune(); err != nil {
		// 清理失败不影响这次备份已经写好。
		return name, nil
	}
	return name, nil
}

// List 按时间从新到旧列出备份。
func (s *Snapshots) List() ([]Snapshot, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]Snapshot, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), snapshotExt) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, Snapshot{Name: entry.Name(), Size: info.Size(), ModTime: info.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// Read 读出某一份备份的原始字节。
func (s *Snapshots) Read(name string) ([]byte, error) {
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return nil, errors.New("备份文件名不合法")
	}
	return os.ReadFile(filepath.Join(s.dir, name))
}

// Prune 保留最近 LocalKeep 份，另外每天留一份最多 DailyKeep 天。
func (s *Snapshots) Prune() ([]string, error) {
	items, err := s.List()
	if err != nil {
		return nil, err
	}
	keep := make(map[string]bool, len(items))
	// 最近 LocalKeep 份一定留下，它们覆盖到的日期也算已经有「每日一份」了，
	// 否则同一天会多留一份重复的。
	days := make(map[string]bool, DailyKeep)
	for index, item := range items {
		if index < LocalKeep {
			keep[item.Name] = true
			if len(item.Name) >= 8 {
				days[item.Name[:8]] = true
			}
			continue
		}
		if len(item.Name) < 8 {
			continue
		}
		day := item.Name[:8]
		if !days[day] && len(days) < DailyKeep {
			days[day] = true
			keep[item.Name] = true
		}
	}
	removed := make([]string, 0, 4)
	for _, item := range items {
		if keep[item.Name] {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, item.Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		removed = append(removed, item.Name)
	}
	return removed, nil
}

// Latest 返回最新一份备份的原始字节，没有就返回 ErrNoSnapshot。
var ErrNoSnapshot = errors.New("还没有本地备份")

// Latest 读出最近一份本地备份。
func (s *Snapshots) Latest() (Snapshot, []byte, error) {
	items, err := s.List()
	if err != nil {
		return Snapshot{}, nil, err
	}
	for _, item := range items {
		data, err := s.Read(item.Name)
		if err != nil {
			return Snapshot{}, nil, fmt.Errorf("读取备份 %s 失败：%w", item.Name, err)
		}
		return item, data, nil
	}
	return Snapshot{}, nil, ErrNoSnapshot
}
