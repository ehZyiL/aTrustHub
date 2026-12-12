package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// projectRepo is the GitHub repository this build comes from.
const projectRepo = "ehZyiL/aTrustHub"

// projectURL is the repository home page, opened by the footer icon.
const projectURL = "https://github.com/" + projectRepo

// ghMirrorPrefix is the mirror that serves github.com pages when the direct
// site is unreachable (the office network blocks it). It only matters for
// builds without an embedded license configuration.
const ghMirrorPrefix = "https://gh-proxy.com/"

// updateInfo describes a release newer than this build.
type updateInfo struct {
	Version string // without the leading "v"
	URL     string // 下载地址（签名清单）或发布页（旧的回退链路）
	Notes   string // first line of the release body
	Source  string // which endpoint answered
	// Signed 为真表示这份信息来自 cf-auth 的签名清单：字段完整，可以校验、
	// 可以直接下载安装。旧链路只能打开浏览器。
	Signed   bool
	SHA256   string
	Size     int64
	FileName string
	Format   string
	// ForceUpdate 表示服务端要求必须升级；Outdated 表示本机构建号低于
	// 服务端最低构建号（此时连许可都拿不到，升级是唯一出路）。
	ForceUpdate bool
	Outdated    bool
}

// projectPageVisible 表示「项目主页」这个 GitHub 入口是否该出现在界面上。
// 授权模式下的安装包可能来自闭源分支，把用户带去公开仓库只会装错包；
// 换成同一个域名下的历史版本页。
func (a *app) projectPageVisible() bool {
	return a.desktopAuth == nil
}

// releasesPage 是授权模式下的「历史版本」入口。下载不要求登录，
// 所以这里只是打开浏览器，不需要任何凭据。
//
// 产品和渠道必须带上：不带时页面会回退到 Connect Hub 的 stable，
// 第二个产品就会看到别的软件的版本列表，也永远看不到自己的 beta。
func (a *app) releasesPage() string {
	config := a.desktopAuth.config
	channel := config.UpdateChannel
	if channel == "" {
		channel = "stable"
	}
	query := url.Values{"product": {config.Product}, "channel": {channel}}
	return strings.TrimSuffix(config.Issuer, "/") + "/desktop-releases.html?" + query.Encode()
}

// releasesPageFor 指向某个版本的更新日志。历史页按版本分块并带 id="v<版本>"，
// 打开后浏览器会直接滚到那一段。
func (a *app) releasesPageFor(version string) string {
	base := a.releasesPage()
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if version == "" {
		return base
	}
	return base + "#v" + url.PathEscape(version)
}

// releaseSources 是旧链路：没有嵌入授权配置的构建继续查 GitHub。
// 有配置的构建走 cf-auth 的签名清单，不再依赖任何第三方镜像。
func releaseSources() []string {
	api := "https://api.github.com/repos/" + projectRepo + "/releases/latest"
	// Reachability measured on the office machine: api.github.com and
	// gh-proxy.com answer; mirror.ghproxy.com times out and ghproxy.net /
	// ghfast.top reply 403, so they are not worth a request. The jsDelivr
	// family serves the version out of mygo.json and is the fallback that
	// actually works behind the Great Firewall.
	manifest := projectRepo + "@main/mygo.json"
	return []string{
		api,
		"https://gh-proxy.com/" + api,
		"https://testingcf.jsdelivr.net/gh/" + manifest,
		"https://gcore.jsdelivr.net/gh/" + manifest,
		"https://cdn.jsdelivr.net/gh/" + manifest,
		"https://raw.githubusercontent.com/" + projectRepo + "/main/mygo.json",
	}
}

// startUpdateScheduler runs the background update checker.
// It checks once shortly after launch, and then every 24 hours, if AutoCheckUpdate is enabled.
func (a *app) startUpdateScheduler() {
	go func() {
		// 启动后延迟 10 秒，等待网络初始化与系统 DNS 就绪
		select {
		case <-a.tickersStop:
			return
		case <-time.After(10 * time.Second):
		}

		if a.configForBackground().Settings.AutoCheckUpdate {
			a.checkForUpdate(false)
		}

		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-a.tickersStop:
				return
			case <-ticker.C:
				if a.configForBackground().Settings.AutoCheckUpdate {
					a.checkForUpdate(false)
				}
			}
		}
	}()
}

// checkForUpdate asks the update source for the newest release.
// When manual is true, it notifies the user via toast even if no update is found or on error.
// When manual is false, it runs silently in the background and only alerts if an update is found.
func (a *app) checkForUpdate(manual bool) {
	if !a.updateChecking.CompareAndSwap(false, true) {
		if manual && a.win != nil {
			a.win.Update(func() {
				a.toast = "正在检查更新，请稍候…"
			})
		}
		return
	}
	defer a.updateChecking.Store(false)

	if manual && a.win != nil {
		a.win.Update(func() {
			a.toast = "正在检查更新…"
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
	defer cancel()

	client := &http.Client{Timeout: 10 * time.Second}
	source, signed := a.updateManifestSource()
	if signed {
		info, err := fetchManifest(ctx, client, source)
		if err != nil {
			a.reportUpdateFailure(manual, err)
			return
		}
		a.applyUpdateCheck(manual, info)
		return
	}

	info, failures, resolved := a.checkLegacySources(ctx, client)
	if info != nil {
		a.applyUpdateCheck(manual, info)
		return
	}
	errMsg := errors.New("检查更新失败：" + strings.Join(failures, " ｜ "))
	if resolved == len(failures) && len(failures) > 0 {
		errMsg = errors.New("检查更新失败：网络暂时无法解析域名，请稍后重试")
	}
	a.reportUpdateFailure(manual, errMsg)
}

// checkLegacySources 是旧链路的探测：逐个镜像试，谁先给出可用答案就用谁。
func (a *app) checkLegacySources(ctx context.Context, client *http.Client) (*updateInfo, []string, int) {
	var failures []string
	noHost := 0
	for i, url := range releaseSources() {
		direct := i == 0
		info, err := fetchLatest(ctx, client, url)
		if err != nil {
			if isResolveError(err) {
				noHost++
			}
			failures = append(failures, shortHost(url)+": "+err.Error())
			continue
		}
		if info == nil {
			continue
		}
		// 直达 GitHub 成功，说明浏览器也打得开；靠镜像才成功时，
		// 「GitHub 图标」也应当跳到镜像上，否则点了是白屏。
		a.markGitHubReach(direct)
		return info, failures, noHost
	}
	return nil, failures, noHost
}

// applyUpdateCheck 把一次成功的查询结果落到界面上。
func (a *app) applyUpdateCheck(manual bool, info *updateInfo) {
	if !versionGreater(info.Version, appBuild) {
		// 服务端已经回到一个不比本机新的版本（典型场景：管理员下架了刚发的
		// 新版本）。此时必须清掉界面上的升级按钮，否则用户点下去拿到的是
		// 一个已经下架的产物。
		a.clearUpdateInfo()
		a.noteUpdate("已是最新版本 " + appBuild + "（来源 " + info.Source + "）")
		if manual {
			a.setUpdateToast("当前已是最新版本 " + appBuild)
		}
		return
	}
	version := info.Version
	a.setUpdateInfo(info)
	if info.ForceUpdate || info.Outdated {
		a.setUpdateToast(fmt.Sprintf("发现新版本 v%s，此版本必须升级后才能使用", version))
	} else {
		a.setUpdateToast(fmt.Sprintf("发现新版本 v%s，点关于页按钮升级", version))
	}
	a.noteUpdate(fmt.Sprintf("发现新版本 v%s（当前 v%s，来源 %s）", version, appBuild, info.Source))
}

// setUpdateInfo 写入更新状态。界面线程与后台检查都会碰这两个字段，有窗口时
// 统一走 win.Update；没有窗口（单元测试、启动初期）时直接写。
func (a *app) setUpdateInfo(info *updateInfo) {
	apply := func() {
		a.update = info
		// 上一轮的失败/进度文案不能留在新版本旁边，否则用户会以为这次也失败了。
		// 只清文案，不动 updateBusy：检查与下载可能同时在跑。
		a.updateStage.Store(nil)
		a.updatePct.Store(0)
	}
	if a.win != nil {
		a.win.Update(apply)
		return
	}
	apply()
}

// clearUpdateInfo 回到「没有可用新版本」状态。只清升级目标，不动预测进度。
func (a *app) clearUpdateInfo() {
	apply := func() {
		a.update = nil
		a.updateStage.Store(nil)
		a.updatePct.Store(0)
	}
	if a.win != nil {
		a.win.Update(apply)
		return
	}
	apply()
}

func (a *app) setUpdateToast(message string) {
	if a.win != nil {
		a.win.Update(func() { a.toast = message })
	}
}

// reportUpdateFailure 记录失败并决定要不要提示。这里的失败有三种：网络不通、
// 服务端还没发布这个平台、清单验签失败。最后一种不是重试就能好的，要点名说清楚。
func (a *app) reportUpdateFailure(manual bool, cause error) {
	if errors.Is(cause, errReleaseNotFound) {
		// 查询成功、只是当前渠道没有可用包：清掉旧按钮，不当成错误告警。
		a.clearUpdateInfo()
		a.noteUpdate("当前渠道没有可用的安装包")
		if manual {
			a.setUpdateToast("当前渠道没有可用的安装包")
		}
		return
	}
	detail := cause.Error()
	a.noteUpdate(detail)
	if manual {
		message := detail
		switch {
		case errors.Is(cause, errUpdateManifest):
			message = "更新清单校验失败：请确认使用的是官方渠道的安装包"
		case errors.Is(cause, errUpdateConfig):
			message = "更新配置与服务端不一致（product 未登记），请联系管理员"
		}
		a.setUpdateToast(message)
	}
	// 启动时我们刚把系统 DNS 还回去，第一次查询常常还没通。别就此放弃，
	// 一分钟后再试一次。
	if !manual && a.updateRetried.CompareAndSwap(false, true) {
		time.AfterFunc(90*time.Second, func() {
			a.noteUpdate("重试检查更新")
			a.checkForUpdate(false)
		})
	}
}

// markGitHubReach remembers whether github.com itself answered, which decides
// where the footer icon sends the browser.
func (a *app) markGitHubReach(direct bool) {
	if a.win != nil {
		a.win.Update(func() { a.ghReachable = direct })
	} else {
		a.ghReachable = direct
	}
	if !direct {
		a.noteUpdate("github.com 直连不可用，链接改走镜像 " + ghMirrorPrefix)
	}
}

// githubPage returns a github.com page URL that this machine can open: the
// mirror prefix is added when the direct site did not answer.
func (a *app) githubPage(url string) string {
	if a.ghReachable {
		return url
	}
	return ghMirrorPrefix + url
}

// noteUpdate records the outcome in the app log without alarming the user.
func (a *app) noteUpdate(line string) {
	if a.bus != nil {
		a.bus.Add("app", "更新检查："+line)
	}
}

// fetchLatest reads one legacy endpoint and returns the release it describes,
// or nil when the answer is unusable.
func fetchLatest(ctx context.Context, client *http.Client, url string) (*updateInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "aTrustHub/"+appBuild)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body := make([]byte, 1<<20)
	n, _ := resp.Body.Read(body)
	raw := strings.TrimSpace(string(body[:n]))
	if raw == "" {
		return nil, fmt.Errorf("空响应")
	}
	if strings.Contains(url, "releases/latest") {
		return parseRelease(raw, url)
	}
	return parseManifest(raw, url)
}

// parseRelease reads GitHub's release JSON.
func parseRelease(raw, url string) (*updateInfo, error) {
	var r struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Body    string `json:"body"`
	}
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, fmt.Errorf("解析发布：%w", err)
	}
	v := strings.TrimPrefix(strings.TrimSpace(r.TagName), "v")
	if v == "" {
		return nil, fmt.Errorf("没有版本号")
	}
	return &updateInfo{
		Version: v,
		URL:     orDefault(r.HTMLURL, projectURL+"/releases/tag/v"+v),
		Notes:   firstLine(r.Body),
		Source:  shortHost(url),
	}, nil
}

// parseManifest falls back to the version field of mygo.json served through a
// CDN, which is bumped with every release.
func parseManifest(raw, url string) (*updateInfo, error) {
	var m struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("解析清单：%w", err)
	}
	v := strings.TrimPrefix(strings.TrimSpace(m.Version), "v")
	if v == "" {
		return nil, fmt.Errorf("清单里没有版本号")
	}
	return &updateInfo{
		Version: v,
		URL:     projectURL + "/releases/tag/v" + v,
		Source:  shortHost(url),
	}, nil
}

// versionGreater reports whether a is a newer release than b.
// It complies with semantic versioning:
//  1. Strips leading "v" if present.
//  2. Compares major.minor.patch numeric parts. Missing parts count as 0.
//  3. If numeric parts are equal, a release without prerelease suffix is strictly
//     newer than one with a prerelease suffix (e.g. "0.1.0" > "0.1.0-dev.11").
//  4. If both have prerelease suffixes, compare them.
func versionGreater(a, b string) bool {
	va, preA := splitPrerelease(strings.TrimPrefix(strings.TrimSpace(a), "v"))
	vb, preB := splitPrerelease(strings.TrimPrefix(strings.TrimSpace(b), "v"))
	pa, pb := strings.Split(va, "."), strings.Split(vb, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		x, y := num(part(pa, i)), num(part(pb, i))
		if x != y {
			return x > y
		}
	}
	// Numeric parts are identical.
	// Standard SemVer: 1.0.0 is greater than 1.0.0-alpha / 1.0.0-dev
	if preA == "" && preB != "" {
		return true
	}
	if preA != "" && preB == "" {
		return false
	}
	if preA != "" && preB != "" {
		return preA > preB
	}
	return false
}

func splitPrerelease(v string) (main, pre string) {
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		return v[:i], v[i+1:]
	}
	return v, ""
}

func part(s []string, i int) string {
	if i < len(s) {
		return s[i]
	}
	return "0"
}

// num reads the leading integer of a version part, ignoring any suffix.
func num(s string) int {
	digits := strings.TrimFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if i := strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
		digits = digits[:i]
	}
	v, err := strconv.Atoi(digits)
	if err != nil {
		return 0
	}
	return v
}

// summaryLine 从版本说明里挑一句能放在按钮旁边的话：跳过 Markdown 标题与
// 列表前缀，取第一行正文，再截到 80 个字符。完整说明在历史页上看。
func summaryLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for _, prefix := range []string{"- ", "* ", "+ "} {
			line = strings.TrimPrefix(line, prefix)
		}
		line = strings.TrimSpace(strings.ReplaceAll(line, "**", ""))
		if line == "" {
			continue
		}
		if len([]rune(line)) > 80 {
			line = string([]rune(line)[:80]) + "…"
		}
		return line
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80]) + "…"
	}
	return s
}

func orDefault(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

// shortHost names an endpoint in one word for the log.
func shortHost(url string) string {
	rest := url
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	if rest == "api.github.com" {
		return "GitHub"
	}
	return rest
}

// openProject opens the repository page in the default browser.
func (a *app) openProject() {
	if err := mygo.Shell.OpenExternal(a.githubPage(projectURL)); err != nil {
		a.toast = "打不开 GitHub：" + err.Error()
	}
}

// openReleases 打开 cf-auth 的历史版本页：授权模式下这就是「去哪下载」。
func (a *app) openReleases() {
	if a.desktopAuth == nil {
		a.openProject()
		return
	}
	if err := mygo.Shell.OpenExternal(a.releasesPage()); err != nil {
		a.toast = "打不开下载页：" + err.Error()
	}
}

// openUpdate 只用于旧链路：那里只有发布页，没有能直接安装的产物。
func (a *app) openUpdate() {
	url := projectURL + "/releases"
	if a.update != nil && a.update.URL != "" {
		url = a.update.URL
	}
	if err := mygo.Shell.OpenExternal(a.githubPage(url)); err != nil {
		a.toast = "打不开下载页：" + err.Error()
	}
}

// isResolveError reports whether a request failed before reaching the host,
// which says nothing about GitHub being blocked — it usually means the machine
// has no working DNS yet.
func isResolveError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such host") ||
		strings.Contains(msg, "lookup ") ||
		strings.Contains(msg, "server misbehaving")
}
