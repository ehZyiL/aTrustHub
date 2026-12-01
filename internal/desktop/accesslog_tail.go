package desktop

import (
	"fmt"
	"path/filepath"

	"github.com/ehzyil/connect-hub/internal/vpn"
)

// accessRecord is one line the TUN helper writes to the access log.
type accessRecord struct {
	Time   int64  `json:"t"`
	Point  string `json:"point"`
	Target string `json:"target"`
	Port   int    `json:"port"`
	OK     bool   `json:"ok"`
}

// accessLogPath is where the TUN helper appends its access records.
func (a *app) accessLogPath() string {
	return filepath.Join(a.dir, "tun-access.log")
}

// publishAccess turns one helper record into an access-log line.
func (a *app) publishAccess(rec accessRecord) {
	target := rec.Target
	if rec.Port > 0 {
		target = fmt.Sprintf("%s:%d", rec.Target, rec.Port)
	}
	appName := a.appNameForHost(rec.Target)
	plain := fmt.Sprintf("%s → %s", target, rec.Point)
	plainFail := fmt.Sprintf("%s ｜ %s", target, rec.Point)
	if appName != "" {
		// Drop the variant logged before the app list was known.
		a.bus.Drop(vpn.AccessOK, plain)
		a.bus.Drop(vpn.AccessFail, plainFail)
	}
	if rec.OK {
		if appName != "" {
			a.bus.Upsert(vpn.AccessOK, fmt.Sprintf("%s → %s ｜ 应用：%s", target, rec.Point, appName))
			return
		}
		a.bus.Upsert(vpn.AccessOK, fmt.Sprintf("%s → %s", target, rec.Point))
		return
	}
	if appName != "" {
		a.bus.Upsert(vpn.AccessFail, fmt.Sprintf("%s ｜ %s ｜ 应用：%s", target, rec.Point, appName))
		return
	}
	a.bus.Upsert(vpn.AccessFail, fmt.Sprintf("%s ｜ %s", target, rec.Point))
}

// appNameForHost finds the application of an online access point that owns
// host, so the access log can name it.
func (a *app) appNameForHost(host string) string {
	if host == "" {
		return ""
	}
	for _, v := range a.mgr.Views() {
		if v.State != vpn.StateOnline {
			continue
		}
		for _, app := range v.Apps {
			if app.Covers(host) {
				return app.Name
			}
		}
	}
	return ""
}
