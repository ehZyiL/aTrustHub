package desktop

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func (a *app) libraryCommands() *appcore.LibraryService {
	if a.store == nil {
		return nil
	}
	a.userLibraryOnce.Do(func() { a.userLibrary = appcore.NewLibraryService(a.store, true) })
	return a.userLibrary
}

// librarySnapshot is read by the UI thread only. Network/background commands
// use the thread-safe service directly and invalidate the window afterwards.
func (a *app) librarySnapshot() library.Document {
	s := a.libraryCommands()
	if s == nil {
		return library.Document{}
	}
	status := s.Status()
	if a.libraryCache.Revision != status.Revision || a.libraryCacheCode != status.Code {
		a.libraryCache, _ = s.Snapshot()
		a.libraryCacheCode = status.Code
	}
	return a.libraryCache
}

func orderedPointViews(views []vpn.View, d library.Document) []vpn.View {
	out := slices.Clone(views)
	pinned := map[string]library.PointPreference{}
	for _, p := range d.Shared.PointPreferences {
		if !p.Pinned {
			continue
		}
		if id := d.LocalPointID(p.PointRef); id != "" {
			pinned[id] = p
		}
	}
	slices.SortStableFunc(out, func(a, b vpn.View) int {
		ap, aok := pinned[a.ID]
		bp, bok := pinned[b.ID]
		if aok != bok {
			if aok {
				return -1
			}
			return 1
		}
		if !aok {
			return 0
		}
		if n := cmp.Compare(bp.PinnedAt, ap.PinnedAt); n != 0 {
			return n
		}
		return cmp.Compare(ap.PointRef, bp.PointRef)
	})
	return out
}

func (a *app) pinPoint(id string, pinned bool) {
	s := a.libraryCommands()
	if s == nil {
		return
	}
	d := a.librarySnapshot()
	if _, err := s.Mutate(d.Revision, library.Mutation{Operation: "point.pin", LocalPointID: id, Pinned: pinned}); err != nil {
		a.setToast("常用接入点保存失败：" + libraryFailureText(appcore.LibraryErrorCode(err)))
	}
	a.invalidate()
}

func libraryFailureText(code string) string {
	switch code {
	case "library_version":
		return "资料格式来自较新版本，请升级后重试"
	case "library_conflict":
		return "资料已经更新，请重试这次操作"
	case "library_limit":
		return "资料容量已满，原有资料已保留"
	case "library_deleted", "library_not_found":
		return "关联记录已经删除，请刷新后重试"
	case "library_invalid":
		return "资料格式无效，原文件已保留"
	default:
		return "暂时无法读取或保存资料，连接功能仍可使用"
	}
}

func libraryFailureHint(code string) string {
	switch code {
	case "library_version":
		return "请升级应用后再重试读取资料；当前配置和连接功能仍可使用。"
	case "library_conflict":
		return "资料已在其他窗口更新，重试读取最新内容后再操作。"
	case "library_limit":
		return "可先清理部分收藏或最近记录，再重试保存。"
	case "library_deleted", "library_not_found":
		return "重试读取资料后重新选择；当前连接功能不受影响。"
	case "library_invalid":
		return "原文件已保留；可重试读取，或继续使用当前配置和连接功能。"
	default:
		return "可重试读取资料；连接功能仍不受影响。"
	}
}

func (a *app) libraryNotice(c *ui.Context) {
	s := a.libraryCommands()
	if s == nil {
		return
	}
	status := s.Status()
	if status.Code == "" {
		return
	}
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, libraryFailureText(status.Code)).FontSize(fontSizeMeta).TextColor(c.Theme().Warning).Wrap()
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, libraryFailureHint(status.Code)).FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted).Wrap()
			if ui.Button(c, "重试读取资料").FontSize(fontSizeMeta).Clicked() {
				if err := s.Retry(); err != nil {
					a.setToast(libraryFailureText(appcore.LibraryErrorCode(err)))
				}
				a.invalidate()
			}
		})
	})
}
