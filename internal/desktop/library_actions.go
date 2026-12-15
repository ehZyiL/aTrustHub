package desktop

import (
	"time"

	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/catalog"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

// browserOpened is the one history path for browser projects, gateway actions,
// homepage tiles and unified search. It is called only after launch succeeds;
// failure here must never result in launching the same browser a second time.
func (a *app) browserOpened(name, rawURL, pointID, siteID string, organization ...string) {
	if rawURL == "" || rawURL == "about:blank" {
		return
	}
	u, err := library.NormalizeURL(rawURL)
	if err != nil {
		return
	}
	s := a.libraryCommands()
	if s == nil {
		return
	}
	if err := s.Reconcile(); err != nil {
		a.setToast("已打开，但最近记录未保存：" + libraryFailureText(appcore.LibraryErrorCode(err)))
		return
	}
	d, err := s.Snapshot()
	if err != nil {
		a.setToast("已打开，但最近记录未保存：" + libraryFailureText(appcore.LibraryErrorCode(err)))
		return
	}
	ref := d.PointRef(pointID)
	if len(organization) == 1 {
		ref = organization[0]
	}
	if siteID != "" {
		site, found := d.Site(siteID)
		if !found || site.URL != u {
			a.setToast("已打开，但网站资料已变化，最近记录未保存")
			return
		}
		ref = site.PointRef
	}
	if pointID != "" && ref == "" {
		a.setToast("已打开，但接入点已变化，最近记录未保存")
		return
	}
	actionID, err := library.NewID()
	if err == nil {
		_, err = s.Mutate(0, library.Mutation{Operation: "recent.opened", Name: name, URL: u, PointRef: ref, SiteID: siteID, ActionID: actionID, OpenedAt: time.Now().UnixMilli()})
	}
	if err != nil {
		a.setToast("已打开，但最近记录未保存：" + libraryFailureText(appcore.LibraryErrorCode(err)))
	}
	a.invalidate()
}

// openLibraryWebsite uses the chosen local route without changing the saved
// site's organizational association. PointRef itself is never an egress rule.
func (a *app) openLibraryWebsite(item librarySiteItem, selectedPointID string) {
	if !a.libraryWebsiteAllowed(item, selectedPointID) {
		return
	}
	v, ok := a.mgr.View(selectedPointID)
	if !ok || v.State != vpn.StateOnline {
		a.setToast("请先连接所选接入点")
		return
	}
	proxy := a.proxyFor(selectedPointID)
	if proxy == "" {
		a.setToast("代理入口尚未就绪，请稍后重试")
		return
	}
	pointID := a.librarySnapshot().LocalPointID(item.PointRef)
	if err := openProxyBrowserFn(proxy, item.URL); err != nil {
		a.setToast("无法启动浏览器：" + err.Error())
		return
	}
	a.browserOpened(item.Name, item.URL, pointID, item.SiteID, item.PointRef)
}

// openLibrarySite 已登录时直接用代理浏览器打开网站；未登录或没有唯一在线接入点时
// 才展示选择弹窗，避免每次点击常用网站都多一次确认。
func (a *app) openLibrarySite(item librarySiteItem) {
	d := a.librarySnapshot()
	if pointID := d.LocalPointID(item.PointRef); pointID != "" {
		if v, ok := a.mgr.View(pointID); ok && v.State == vpn.StateOnline {
			a.openLibraryWebsite(item, pointID)
			return
		}
		a.libraryOpening = siteOpenDraft{open: true, item: item}
		return
	}
	online := ""
	count := 0
	for _, p := range a.cfg.Points {
		if v, ok := a.mgr.View(p.ID); ok && v.State == vpn.StateOnline {
			online, count = p.ID, count+1
		}
	}
	if count == 1 {
		a.openLibraryWebsite(item, online)
		return
	}
	a.libraryOpening = siteOpenDraft{open: true, item: item}
}

func (a *app) libraryWebsiteAllowed(item librarySiteItem, pointID string) bool {
	if !a.catalogWebAllowed(catalog.Entry{Services: item.Services}) {
		return false
	}
	// Also protect homepage/project actions after the search dialog has closed.
	// A URL association is only a convenience gate, never a route permission.
	view, ok := a.mgr.View(pointID)
	if !ok {
		a.setToast("接入点已变化，请重新选择")
		return false
	}
	for _, service := range view.Apps {
		if publishedServiceURL(service) == item.URL && !a.appEnabled(pointID, service.ID) {
			a.setToast("关联服务未启用，请先在服务详情中启用代理")
			return false
		}
	}
	return true
}

func (a *app) launchWebsite(name, target, pointID, siteID string, launch func() error) error {
	if err := launch(); err != nil {
		return err
	}
	a.browserOpened(name, target, pointID, siteID)
	return nil
}
