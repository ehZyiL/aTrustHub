package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ehzyil/connect-hub/internal/cdp"
	"github.com/ehzyil/connect-hub/internal/model"
)

// 单点登录用真正的浏览器完成，再把「授权码」交给客户端自己去登录。
//
// 为什么不能直接把浏览器的 cookie 拿来用：TCP 隧道要校验签名和设备号
// （服务器回 sig or deviceId verify failed），浏览器里的会话属于「网页
// 客户端」，换一个设备号根本过不去。所以这里只借用浏览器的身份会话去换
// 一张票，登录仍然由客户端自己做，会话才是它自己的。
func (a *app) cdpLoginCallback(ctx context.Context, point *model.AccessPoint, loginURL string) (string, error) {
	if point == nil {
		return "", errors.New("接入点不存在")
	}
	name := point.Name
	logf := func(format string, args ...any) {
		a.appLogf("[%s] "+format, append([]any{name}, args...)...)
	}
	if !a.browserLoginMu.TryLock() {
		return "", errors.New("已经在用浏览器登录，请在弹出的窗口里完成")
	}
	defer a.browserLoginMu.Unlock()

	exe := browserExecutable()
	if exe == "" {
		return "", errors.New("没有找到支持单点登录的浏览器，请安装 Chrome、Edge 或 Chromium")
	}
	host := point.Server
	if point.Port != 0 && point.Port != 443 {
		host = fmt.Sprintf("%s:%d", point.Server, point.Port)
	}
	profile := filepath.Join(a.dir, "browser", point.ID)
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return "", fmt.Errorf("无法创建浏览器配置目录：%w", err)
	}

	port, err := cdp.FreePort()
	if err != nil {
		return "", fmt.Errorf("无法分配调试端口：%w", err)
	}

	// 上次留下的浏览器还在跑就直接用它，否则新启动会被它接管、端口不监听。
	var client *cdp.Client
	var proc *browserProc
	var tempProfile string
	defer func() {
		if proc != nil {
			stopBrowser(client, proc)
		} else if client != nil {
			closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = client.CloseBrowser(closeCtx)
			cancel()
		}
		if client != nil {
			_ = client.Close()
		}
		clearBrowserState(a.dir, point.ID)
		if tempProfile != "" {
			_ = os.RemoveAll(tempProfile)
		}
	}()
	if st, ok := readBrowserState(a.dir, point.ID); ok {
		if c, err := cdp.AttachFor(ctx, st.Port, host); err == nil {
			client, port = c, st.Port
			logf("复用已打开的浏览器（调试端口 %d）", port)
		}
	}
	if client == nil {
		// Windows 上关掉窗口后进程常常还活着，下一次启动会被它接管、
		// 调试端口不监听，于是只能退到临时配置目录——那看起来就是
		// 「每次都开一个新的、上次的登录状态没了」。
		killBrowsersUsingProfile(profile, logf)
		logf("浏览器登录：启动 %s，调试端口 %d", filepath.Base(exe), port)
		proc, err = launchBrowser(exe, profile, port, "about:blank")
		if err != nil {
			return "", fmt.Errorf("启动浏览器失败：%w", err)
		}
		writeBrowserState(a.dir, point.ID, browserState{PID: proc.cmd.Process.Pid, Port: port})
		client, err = attachWhenReady(ctx, port, host)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			// 同一配置目录已有实例时，新启动会被接管并立即退出，端口不会打开。
			// 用户把窗口关掉时不要再启动一个：那看起来像是「关了又弹」。
			if proc.Exited() {
				return "", errors.New("浏览器已关闭")
			}
			logf("浏览器 18 秒内没有响应（%v），改用临时配置目录重试；这一次不会带上已保存的密码与登录状态", err)
			proc.Stop()
			unique := fmt.Sprintf("%s-%d", profile, time.Now().Unix())
			tempProfile = unique
			port, err = cdp.FreePort()
			if err != nil {
				return "", fmt.Errorf("无法分配调试端口：%w", err)
			}
			proc, err = launchBrowser(exe, unique, port, "about:blank")
			if err != nil {
				return "", fmt.Errorf("启动浏览器失败：%w", err)
			}
			writeBrowserState(a.dir, point.ID, browserState{PID: proc.cmd.Process.Pid, Port: port})
			client, err = attachWhenReady(ctx, port, host)
			if err != nil {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				return "", fmt.Errorf("连接浏览器失败：%w", err)
			}
		}
	}
	if err := client.Enable(ctx); err != nil {
		logf("开启调试域失败：%v", err)
	}
	// 直接打开服务器的认证地址：它会 302 到身份提供方，登录后在同一
	// 标签页里带着票跳回来。这样不会冒出第二个标签页，也就不会出现
	// 「界面停在空白新标签页上」。
	logf("请在打开的浏览器里完成登录，登录成功后会自动继续")
	got := make(chan loginCallbackResult, 1)
	if err := watchLoginCallback(ctx, client, host, got); err != nil {
		return "", fmt.Errorf("无法拦截回跳地址：%w", err)
	}
	if err := client.Navigate(ctx, loginURL); err != nil {
		return "", fmt.Errorf("打开认证地址失败：%w", err)
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case result := <-got:
			if result.err != nil {
				return "", fmt.Errorf("拦截回跳请求失败：%w", result.err)
			}
			logf("已取得回调地址，交由客户端登录")
			return result.url, nil
		case <-ticker.C:
			if !pageAlive(ctx, client) {
				next, err := cdp.AttachFor(ctx, port, host)
				if err != nil {
					return "", errors.New("浏览器已关闭")
				}
				_ = client.Close()
				client = next
				if err := watchLoginCallback(ctx, client, host, got); err != nil {
					return "", fmt.Errorf("无法在新标签页拦截回跳地址：%w", err)
				}
				logf("登录页已切换到新的标签页")
			}
		}
	}
}

type loginCallbackResult struct {
	url string
	err error
}

func watchLoginCallback(ctx context.Context, client *cdp.Client, host string, got chan<- loginCallbackResult) error {
	// 只拦 passport 的回调。门户的 shortcut.html 里那个 data.ticket 是票
	// 换过一次之后的产物，拿它再去换票会被服务器拒绝（data not found）。
	pattern := fmt.Sprintf("*://%s/passport/v1/auth/*", host)
	client.OnEvent(func(method string, params json.RawMessage) {
		if method != "Fetch.requestPaused" {
			return
		}
		var ev struct {
			RequestID string `json:"requestId"`
			Request   struct {
				URL string `json:"url"`
			} `json:"request"`
		}
		if json.Unmarshal(params, &ev) != nil || ev.Request.URL == "" {
			return
		}
		go func() {
			requestCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			callback, err := url.Parse(ev.Request.URL)
			if err != nil || !strings.EqualFold(callback.Host, host) ||
				!strings.HasPrefix(callback.Path, "/passport/v1/auth/") {
				_ = client.ContinueRequest(requestCtx, ev.RequestID)
				return
			}
			err = client.DropRequest(requestCtx, ev.RequestID)
			select {
			case got <- loginCallbackResult{url: ev.Request.URL, err: err}:
			default:
			}
		}()
	})
	return client.PauseRequests(ctx, pattern)
}

// pageAlive reports whether the attached page still answers.
func pageAlive(ctx context.Context, client *cdp.Client) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var href string
	return client.Evaluate(probeCtx, `location.href`, &href) == nil
}

// launchBrowser starts a Chromium for the login window, with its own profile
// and a DevTools port.
// browserProc is a launched browser plus a way to tell whether it is gone.
type browserProc struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func launchBrowser(exe, profile string, port int, start string) (*browserProc, error) {
	cmd := exec.Command(exe,
		fmt.Sprintf("--remote-debugging-port=%d", port),
		"--user-data-dir="+profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-sync",
		// 自签证书不忽略的话页面停在证书错误上，会话根本建立不起来。
		"--ignore-certificate-errors",
		// 这是给自动化用的窗口：不要「恢复页面」气泡，也不要
		// 「不受支持的命令行标记」提示条挡着登录表单。
		"--hide-crash-restore-bubble",
		"--test-type",
		"--disable-session-crashed-bubble",
		"--noerrdialogs",
		"--disable-infobars",
		start,
	)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &browserProc{cmd: cmd, done: make(chan struct{})}
	go func() {
		_, _ = cmd.Process.Wait()
		close(p.done)
	}()
	return p, nil
}

// stopBrowser asks the browser to close itself so it flushes its profile —
// cookies, and the password the user may have just saved — then kills it if it
// is still there. Killing straight away is why a saved password could disappear
// between two logins.
func stopBrowser(client *cdp.Client, proc *browserProc) {
	if proc == nil {
		return
	}
	if client != nil {
		// 给「保存密码」的提示条留一点时间：它出现在登录提交之后，
		// 立刻关窗等于把它一起关掉，下次自然就没有可填的密码。
		time.Sleep(1500 * time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = client.CloseBrowser(ctx)
		cancel()
		select {
		case <-proc.done:
			return
		case <-time.After(3 * time.Second):
		}
	}
	proc.Stop()
}

// Exited reports whether the browser was closed.
func (p *browserProc) Exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// Stop closes the browser and waits for it to go away.
func (p *browserProc) Stop() {
	if p == nil {
		return
	}
	_ = p.cmd.Process.Kill()
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
	}
}

// attachWhenReady waits for the freshly started browser's DevTools endpoint.
//
// The budget is generous on purpose: a first start on a cold machine (Windows
// especially) can take well over ten seconds. Timing out early is not free —
// the caller then falls back to a throw-away profile, which loses the cookies
// and saved passwords the user built up in the real one.
func attachWhenReady(ctx context.Context, port int, host string) (*cdp.Client, error) {
	var lastErr error
	for i := 0; i < 60; i++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		client, err := cdp.AttachFor(ctx, port, host)
		if err == nil {
			return client, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("浏览器没有响应")
	}
	return nil, lastErr
}

// browserState remembers the login browser of a point, so the next attempt
// attaches to it instead of starting a second one on the same profile.
type browserState struct {
	PID  int `json:"pid"`
	Port int `json:"port"`
}

func browserStatePath(dir, id string) string {
	return filepath.Join(dir, "browser", id+".json")
}

func readBrowserState(dir, id string) (browserState, bool) {
	var st browserState
	data, err := os.ReadFile(browserStatePath(dir, id))
	if err != nil {
		return st, false
	}
	if err := json.Unmarshal(data, &st); err != nil || st.Port == 0 {
		return st, false
	}
	return st, true
}

func writeBrowserState(dir, id string, st browserState) {
	path := browserStatePath(dir, id)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	if data, err := json.Marshal(st); err == nil {
		_ = os.WriteFile(path, data, 0o600)
	}
}

// closeLoginBrowser stops a browser this app started for a point's login.
func closeLoginBrowser(dir, id string) {
	st, ok := readBrowserState(dir, id)
	if !ok {
		return
	}
	if proc, err := os.FindProcess(st.PID); err == nil {
		_ = proc.Kill()
	}
	clearBrowserState(dir, id)
}

func clearBrowserState(dir, id string) {
	_ = os.Remove(browserStatePath(dir, id))
}

// browserExecutable finds a Chromium browser that accepts the DevTools port.
func browserExecutable() string {
	switch runtime.GOOS {
	case "linux":
		return findChromium()
	case "darwin":
		for _, p := range []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		} {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	case "windows":
		candidates := []string{
			filepath.Join(os.Getenv("ProgramFiles"), `Google\Chrome\Application\chrome.exe`),
			filepath.Join(os.Getenv("ProgramFiles(x86)"), `Google\Chrome\Application\chrome.exe`),
			filepath.Join(os.Getenv("LocalAppData"), `Google\Chrome\Application\chrome.exe`),
			filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
		}
		for _, p := range candidates {
			if p == "" {
				continue
			}
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return ""
}

// killBrowsersUsingProfile stops browser processes that still hold profile.
// A running instance makes a new launch hand off and exit, which is why a
// login sometimes had to fall back to a throwaway profile.
func killBrowsersUsingProfile(profile string, logf func(string, ...any)) {
	if profile == "" {
		return
	}
	if runtime.GOOS == "windows" {
		quoted := strings.ReplaceAll(profile, "'", "''")
		script := "Get-CimInstance Win32_Process -Filter \"Name='chrome.exe' OR Name='msedge.exe' OR Name='chromium.exe'\" " +
			"| Where-Object { $_.CommandLine -and $_.CommandLine.Contains('" + quoted + "') } " +
			"| ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }"
		if err := newCmd("powershell", "-NoProfile", "-NonInteractive", "-Command", script).Run(); err == nil {
			logf("已关闭仍占用浏览器配置的旧实例")
		}
		return
	}
	out, err := exec.Command("ps", "-axo", "pid=,command=").Output()
	if err != nil {
		return
	}
	needle := "--user-data-dir=" + profile
	killed := 0
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, needle) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		var pid int
		if _, err := fmt.Sscanf(fields[0], "%d", &pid); err != nil || pid <= 0 {
			continue
		}
		if proc, err := os.FindProcess(pid); err == nil {
			if proc.Kill() == nil {
				killed++
			}
		}
	}
	if killed > 0 {
		logf("已关闭 %d 个仍占用浏览器配置的旧实例", killed)
	}
}

// clearBrowserLoginProfile forgets everything the login browser kept for a
// point: cookies, localStorage, the identity provider's session. The next
// browser login therefore starts empty, so "退出登录" really means a different
// account can be used.
func (a *app) clearBrowserLoginProfile(pointID string) {
	if pointID == "" {
		return
	}
	// 还开着的登录浏览器先把进程收掉，否则文件被占用删不干净。
	closeLoginBrowser(a.dir, pointID)
	base := filepath.Join(a.dir, "browser", pointID)
	if err := os.RemoveAll(base); err != nil {
		a.appLogf("清除浏览器登录数据失败：%v", err)
	} else {
		a.appLogf("已清除该接入点的浏览器登录数据（cookie / localStorage）")
	}
	// 重试时会让临时配置目录，一并清掉。
	if matches, err := filepath.Glob(base + "-*"); err == nil {
		for _, m := range matches {
			_ = os.RemoveAll(m)
		}
	}
}
