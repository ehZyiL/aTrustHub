package backup

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"sort"

	"github.com/ehzyil/connect-hub/internal/model"
)

// ErrShrink 表示这次合并会让接入点大幅减少，通常意味着远端拿到的是坏包，
// 或者某台设备误删了一大批。用户明确确认后才能强制执行。
var ErrShrink = errors.New("接入点数量大幅减少，已阻止写回")

// ShrinkFloor 是允许自动写回的最低比例：少于基准的 70% 就拦下来。
const ShrinkFloor = 0.7

// MergeResult 是合并结果加上没有自动消掉的冲突。
type MergeResult struct {
	Payload   Payload
	Conflicts []Conflict
	// Added / Removed / Changed 是相对 base 的统计，恢复预览直接用。
	Added   int
	Removed int
	Changed int
}

// Merge 做三方合并：base 是上次同步成功时的内容，local 是本机当前内容，
// remote 是远端现在的内容。force 为真时跳过缩水保护。
func Merge(base, local, remote Payload, force bool) (MergeResult, error) {
	merged := Payload{
		Secrets:    map[string]string{},
		Meta:       map[string]int64{},
		Tombstones: map[string]int64{},
	}
	var conflicts []Conflict

	// 接入点先按本机顺序排，远端独有的再按 ID 追加，保证界面顺序稳定。
	ids := make([]string, 0, len(local.Points)+len(remote.Points))
	seen := map[string]bool{}
	for _, point := range local.Points {
		if !seen[point.ID] {
			seen[point.ID] = true
			ids = append(ids, point.ID)
		}
	}
	extra := make([]string, 0, len(remote.Points))
	for _, point := range remote.Points {
		if !seen[point.ID] {
			seen[point.ID] = true
			extra = append(extra, point.ID)
		}
	}
	sort.Strings(extra)
	ids = append(ids, extra...)
	// 只在 base 里出现过的 ID（本机和远端都删了）不需要再加进结果。
	for id := range base.Meta {
		if seen[id] {
			continue
		}
		if _, ok := base.Point(id); ok {
			seen[id] = true
		}
	}

	for _, id := range ids {
		lp, lok := local.Point(id)
		rp, rok := remote.Point(id)
		bp, bok := base.Point(id)

		lts := localTimestamp(local, id)
		rts := remoteTimestamp(remote, id)
		ldel := local.Tombstones[id] > 0
		rdel := remote.Tombstones[id] > 0

		switch {
		case lok && rok:
			switch {
			case samePoint(lp, rp):
				merged.Points = append(merged.Points, rp)
				merged.Meta[id] = maxInt64(lts, rts)
			case bok && samePoint(lp, bp):
				// 本机没动，远端改了。
				merged.Points = append(merged.Points, rp)
				merged.Meta[id] = maxInt64(rts, lts)
			case bok && samePoint(rp, bp):
				// 远端没动，本机改了。
				merged.Points = append(merged.Points, lp)
				merged.Meta[id] = maxInt64(lts, rts)
			default:
				// 两端都改过：后写的留下，另一份改名成副本，绝不静默丢弃。
				winner, loser := lp, rp
				winnerTS, loserTS := lts, rts
				loserDevice := remote.Origin
				if rts > lts {
					winner, loser = rp, lp
					winnerTS, loserTS = rts, lts
					loserDevice = local.Origin
				}
				merged.Points = append(merged.Points, winner)
				merged.Meta[id] = winnerTS
				copyPoint := loser
				copyPoint.ID = conflictID(id, loserTS)
				if copyPoint.Name == "" {
					copyPoint.Name = "接入点"
				}
				if loserDevice == "" {
					loserDevice = "另一台设备"
				}
				copyPoint.Name = fmt.Sprintf("%s（来自 %s）", copyPoint.Name, loserDevice)
				merged.Points = append(merged.Points, copyPoint)
				merged.Meta[copyPoint.ID] = loserTS
				conflicts = append(conflicts, Conflict{Kind: "point", ID: id, Name: winner.Name,
					Device: loserDevice, Detail: "两端都改过，已保留两份", At: now()})
			}
		case lok && !rok:
			if rdel {
				// 远端删了，看谁更晚。删除更新就删掉，否则本机的修改优先。
				if remote.Tombstones[id] >= lts {
					merged.Tombstones[id] = remote.Tombstones[id]
					continue
				}
				merged.Points = append(merged.Points, lp)
				merged.Meta[id] = lts
				continue
			}
			if bok && !samePoint(lp, bp) {
				conflicts = append(conflicts, Conflict{Kind: "point", ID: id, Name: lp.Name,
					Detail: "远端缺少这个接入点，已按本机内容保留", At: now()})
			}
			merged.Points = append(merged.Points, lp)
			merged.Meta[id] = lts
		case !lok && rok:
			if ldel {
				if local.Tombstones[id] >= rts {
					merged.Tombstones[id] = local.Tombstones[id]
					continue
				}
				merged.Points = append(merged.Points, rp)
				merged.Meta[id] = rts
				continue
			}
			merged.Points = append(merged.Points, rp)
			merged.Meta[id] = rts
		default:
			// 两边都没有这个接入点：把删除标记留下，别让它以后被复活。
			if at := maxInt64(local.Tombstones[id], remote.Tombstones[id]); at > 0 {
				merged.Tombstones[id] = at
			}
		}
	}

	// 删除标记在结果里已经不存在对应接入点时保留；存在则说明被上面的修改救回来了。
	for id, at := range local.Tombstones {
		if _, ok := merged.Point(id); !ok {
			merged.Tombstones[id] = maxInt64(merged.Tombstones[id], at)
		}
	}
	for id, at := range remote.Tombstones {
		if _, ok := merged.Point(id); !ok {
			merged.Tombstones[id] = maxInt64(merged.Tombstones[id], at)
		}
	}

	// 设置：按「谁改过」推进，两端都改了就比时间戳。
	nl := DeviceLocalSettings(local.Settings)
	nr := DeviceLocalSettings(remote.Settings)
	nb := DeviceLocalSettings(base.Settings)
	switch {
	case reflect.DeepEqual(nl, nr):
		merged.Settings = local.Settings
	case reflect.DeepEqual(nl, nb):
		merged.Settings = remote.Settings
		merged.SettingsAt = remote.SettingsAt
	case reflect.DeepEqual(nr, nb):
		merged.Settings = local.Settings
		merged.SettingsAt = local.SettingsAt
	case remote.SettingsAt > local.SettingsAt:
		merged.Settings = remote.Settings
		merged.SettingsAt = remote.SettingsAt
		conflicts = append(conflicts, Conflict{Kind: "settings", Detail: "两端都改了设置，已采用远端",
			Device: remote.Origin, At: now()})
	default:
		merged.Settings = local.Settings
		merged.SettingsAt = local.SettingsAt
	}
	if merged.SettingsAt == 0 {
		merged.SettingsAt = maxInt64(local.SettingsAt, remote.SettingsAt)
	}

	// 密钥逐条合并：只有一端改过就听改过的那端。
	for _, key := range unionKeys(local.Secrets, remote.Secrets, base.Secrets) {
		lv := local.Secrets[key]
		rv := remote.Secrets[key]
		bv := base.Secrets[key]
		switch {
		case lv == rv:
			if lv != "" {
				merged.Secrets[key] = lv
			}
		case lv == bv:
			if rv != "" {
				merged.Secrets[key] = rv
			}
		case rv == bv:
			if lv != "" {
				merged.Secrets[key] = lv
			}
		default:
			// 两端都改了同一条密码：保留本机，记一条冲突让用户知道要重输。
			if lv != "" {
				merged.Secrets[key] = lv
			}
			conflicts = append(conflicts, Conflict{Kind: "secret", ID: key,
				Detail: "两端都改过这条密码，已保留本机", Device: remote.Origin, At: now()})
		}
	}
	merged.SecretsAt = maxInt64(local.SecretsAt, remote.SecretsAt)

	if !force && len(base.Points) > 0 {
		floor := int(float64(len(base.Points)) * ShrinkFloor)
		if len(merged.Points) < floor {
			return MergeResult{}, fmt.Errorf("%w：从 %d 个减到 %d 个", ErrShrink, len(base.Points), len(merged.Points))
		}
	}

	merged.Conflicts = mergeConflicts(local.Conflicts, remote.Conflicts, conflicts)
	merged.Origin = local.Origin
	if merged.Origin == "" {
		merged.Origin = remote.Origin
	}

	result := MergeResult{Payload: merged, Conflicts: merged.Conflicts}
	result.Added = len(merged.Points) - countPresent(base, local)
	result.Removed = len(base.Points) - countKept(base, merged)
	result.Changed = countChanged(base, merged)
	return result, nil
}

// countPresent 用于统计新增：合并后比基准多出来的部分。
func countPresent(base, local Payload) int {
	count := 0
	for _, point := range local.Points {
		if _, ok := base.Point(point.ID); !ok {
			count++
		}
	}
	return count
}

func countKept(base, merged Payload) int {
	count := 0
	for _, point := range base.Points {
		if _, ok := merged.Point(point.ID); ok {
			count++
		}
	}
	return count
}

// countChanged 统计内容被改过的接入点，供预览显示。
func countChanged(base, merged Payload) int {
	count := 0
	for _, point := range merged.Points {
		if bp, ok := base.Point(point.ID); ok && !samePoint(bp, point) {
			count++
		}
	}
	return count
}

func mergeConflicts(sets ...[]Conflict) []Conflict {
	seen := map[string]bool{}
	out := make([]Conflict, 0, 8)
	for _, set := range sets {
		for _, conflict := range set {
			key := conflict.Kind + "|" + conflict.ID + "|" + conflict.Detail
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, conflict)
			if len(out) >= 50 {
				return out
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func unionKeys(maps ...map[string]string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 8)
	for _, m := range maps {
		for key := range m {
			if !seen[key] {
				seen[key] = true
				out = append(out, key)
			}
		}
	}
	sort.Strings(out)
	return out
}

func localTimestamp(p Payload, id string) int64 {
	return maxInt64(p.Meta[id], 0)
}

func remoteTimestamp(p Payload, id string) int64 { return localTimestamp(p, id) }

func conflictID(id string, at int64) string {
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return fmt.Sprintf("%s-c%d", id, at)
	}
	return fmt.Sprintf("%s-c%d%s", id, at, hex.EncodeToString(suffix))
}

func samePoint(a, b model.AccessPoint) bool { return reflect.DeepEqual(a, b) }

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
