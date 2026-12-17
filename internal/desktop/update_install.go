package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// 更新分两段：先试自动安装，装不了就落下安装包并打开它，让用户自己点完。
//
// 自动安装只在 Windows 上成立：那里的安装包是 per-user 的 NSIS 安装器
// （RequestExecutionLevel user），/S 就能静默装好。macOS 的 .app 目前是
// ad-hoc 签名、未公证，静默替换会撞上 Gatekeeper；Linux 的系统助手在
// /usr/local/libexec，换掉要 root。这两个平台由 applyUpdate 返回
// errUpdateManualOnly，走「下载 + 打开」。

// updateProgressPercent 是下载进度，0-100。UI 每帧直接读，不经过 win.Update。
func (a *app) updateProgressPercent() int {
	return int(a.updatePct.Load())
}

func (a *app) updateStageText() string {
	if stage := a.updateStage.Load(); stage != nil {
		return *stage
	}
	return ""
}

func (a *app) setUpdateStage(stage string, percent int) {
	a.updateStage.Store(&stage)
	a.updatePct.Store(int64(percent))
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *app) clearUpdateStage() {
	a.updateStage.Store(nil)
	a.updatePct.Store(0)
	a.updateBusy.Store(false)
	if a.win != nil {
		a.win.Invalidate()
	}
}

// startUpdate 是「立即更新」按钮：能自动装就自动装，装不了就退回手动。
// 在 UI 线程上先把 a.update 取到局部变量：下载在后台 goroutine 里跑，
// 期间如果检查更新又写了一次 a.update，直接读字段就是数据竞争。
func (a *app) startUpdate() {
	info := a.update
	if info == nil {
		return
	}
	if !info.Signed {
		// 旧链路只有发布页，没有可以校验的产物。
		a.openUpdate()
		return
	}
	a.runUpdate(info, true)
}

// downloadOnly 是「只下载安装包」：同样是先下载校验，然后交给用户。
func (a *app) downloadOnly() {
	info := a.update
	if info == nil {
		return
	}
	a.runUpdate(info, false)
}

func (a *app) runUpdate(info *updateInfo, allowAutoInstall bool) {
	if !info.Signed {
		return
	}
	if !a.updateBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer a.updateBusy.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		a.performUpdate(ctx, info, allowAutoInstall)
	}()
}

// performUpdate 是同步实现，由 runUpdate 包在 goroutine 里跑；测试直接调用它，
// 否则要等一个后台协程跑完才能断言「退出应用没有发生」。
func (a *app) performUpdate(ctx context.Context, info *updateInfo, allowAutoInstall bool) {
	path, err := a.downloadArtifact(ctx, info)
	if err != nil {
		a.setUpdateStage("更新失败："+err.Error(), 0)
		a.noteUpdate("下载安装包失败：" + err.Error())
		return
	}
	a.noteUpdate("安装包已下载并校验：" + path)

	if allowAutoInstall && a.autoInstallAllowed(info) {
		a.setUpdateStage("正在启动安装程序…", 100)
		if err := a.applyUpdateTo(path, info); err == nil {
			// 安装器会等本进程退出后再覆盖文件，所以先把应用关掉。
			a.quitForUpdate()
			return
		}
		a.noteUpdate("自动安装无法启动，改为手动安装")
	}
	a.finishManualInstall(path, info)
}

// canAutoInstall 把「平台支持」和「拿到的产物形态」一起判。服务端只把
// exe/dmg/tar.gz 放进清单，但这边仍要自己卡一道：把一个 zip 当 NSIS
// 安装包执行只会留一堆半成品文件。
func (a *app) canAutoInstall(info *updateInfo) bool {
	return autoInstallDecision(updateAutoInstall(), runtime.GOOS, info.Format)
}

// autoInstallDecision 是纯函数形式，平台能力作为参数传入，方便三个平台的
// 组合都断言一遍（本机只能跑其中一个）。
func autoInstallDecision(platformSupports bool, goos, format string) bool {
	return platformSupports && formatAllowsAutoInstall(goos, format)
}

func (a *app) autoInstallAllowed(info *updateInfo) bool {
	if a.autoInstallFn != nil {
		return a.autoInstallFn(info)
	}
	return a.canAutoInstall(info)
}

// 测试注入点：默认走真实实现。安装与「打开安装包」都会碰系统外壳，
// 用例里不能真的去启动安装程序。
func (a *app) applyUpdateTo(path string, info *updateInfo) error {
	if a.applyUpdateFn != nil {
		return a.applyUpdateFn(path, info)
	}
	return applyUpdate(path, info.Version)
}

// finishManualInstall 把安装包交给系统：macOS 会挂载 dmg，Linux 会打开归档
// 管理器，Windows 只在文件管理器里定位到文件。用户看到的是一句明确的下一步，
// 而不是「已下载」。
func (a *app) finishManualInstall(path string, info *updateInfo) {
	a.clearUpdateStage()
	step := a.manualInstallFn
	if step == nil {
		step = manualInstallStep
	}
	hint := step(path, info)
	if a.win != nil {
		a.win.Update(func() { a.toast = hint })
	}
	a.noteUpdate(hint)
}

// quitForUpdate 跳过「真的要退出吗」的确认：这里退出是升级流程的一部分，
// 再问一次只会让安装器在后台等一个已经没人管的进程。
func (a *app) quitForUpdate() {
	if a.win != nil {
		a.win.Update(func() {
			a.toast = "正在安装新版本…"
			a.doQuit()
		})
		return
	}
	a.doQuit()
}

// downloadArtifact 下载并校验安装包，返回本地路径。校验失败一律删除：留着
// 一个摘要不对的文件，只会被下一次「打开安装包」误用。
//
// 落盘位置是用户的「下载」文件夹：自动升级成功时由升级脚本删掉，失败时
// 用户能直接在那里找到安装包，而不是埋在 %TEMP%\connect-hub-update-xxxx。
func (a *app) downloadArtifact(ctx context.Context, info *updateInfo) (string, error) {
	if info.FileName == "" || !validArtifactName(info.FileName) {
		return "", errors.New("安装包文件名不合法")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "aTrustHub/"+appBuild)
	client := &http.Client{Timeout: 30 * time.Minute}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", response.StatusCode)
	}

	dir, owned, err := a.updateDownloadDir()
	if err != nil {
		return "", err
	}
	// 失败时只删自己刚下的那个文件（以及自己建的临时目录），绝不删整个
	// 目标目录：现在默认落盘位置是用户的「下载」文件夹。
	fail := func(cause error) (string, error) {
		_ = os.Remove(filepath.Join(dir, info.FileName))
		if owned {
			_ = os.RemoveAll(dir)
		}
		return "", cause
	}
	path := filepath.Join(dir, info.FileName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fail(err)
	}

	digest := sha256.New()
	progress := &progressWriter{total: info.Size, report: func(percent int) {
		a.setUpdateStage(fmt.Sprintf("正在下载 v%s（%d%%）", info.Version, percent), percent)
	}}
	written, copyErr := io.Copy(io.MultiWriter(file, digest), io.TeeReader(response.Body, progress))
	closeErr := file.Close()
	if copyErr != nil {
		return fail(copyErr)
	}
	if closeErr != nil {
		return fail(closeErr)
	}
	if info.Size > 0 && written != info.Size {
		return fail(fmt.Errorf("下载不完整：%d/%d 字节", written, info.Size))
	}
	actual := hex.EncodeToString(digest.Sum(nil))
	if !strings.EqualFold(actual, info.SHA256) {
		return fail(errors.New("安装包摘要不匹配，已丢弃"))
	}
	return path, nil
}

// updateDownloadDir 返回本次安装包的落盘目录，第二返回值表示这个目录是不是
// 我们临时建的（失败时整目录清掉，不留空壳）。测试里替换成临时目录。
func (a *app) updateDownloadDir() (string, bool, error) {
	if a.downloadDirFn != nil {
		dir, err := a.downloadDirFn()
		return dir, false, err
	}
	return defaultDownloadDir()
}

// defaultDownloadDir 就是用户默认的下载文件夹。拿不到主目录（或建不出来）时
// 退回系统临时目录，至少还能下载成功，不至于整个更新链路直接失效。
func defaultDownloadDir() (string, bool, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		dir, err := os.MkdirTemp("", "connect-hub-update-")
		return dir, true, err
	}
	dir := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		tmp, tmpErr := os.MkdirTemp("", "connect-hub-update-")
		return tmp, true, tmpErr
	}
	return dir, false, nil
}

// progressWriter 只在百分比变化时才回调，避免每 32KB 就重绘一次。
type progressWriter struct {
	total  int64
	done   int64
	last   int
	report func(int)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	w.done += int64(len(p))
	percent := 0
	switch {
	case w.total > 0:
		percent = int(w.done * 100 / w.total)
	case w.done > 0:
		// 清单没给大小时只能给个「正在下载」的确定感。
		percent = 1
	}
	if percent > 100 {
		percent = 100
	}
	if percent != w.last {
		w.last = percent
		if w.report != nil {
			w.report(percent)
		}
	}
	return len(p), nil
}
