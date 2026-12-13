package capture

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/license"
	"github.com/mythologyli/zju-connect/hublicense"
)

// licensedHelper 起一个发 hello 的假助手：challenge 非空表示它来自正式包。
func licensedHelper(t *testing.T, challenge *hublicense.Challenge) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "control.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		hello := frame{Version: ProtocolVersion, Type: "hello", Token: strings.Repeat("a", 64), Challenge: challenge}
		_ = writeFrame(conn, hello)
	}()
	return path
}

// startChallenge 是正式包助手发起的一次「开始接管」握手。
func startChallenge() *hublicense.Challenge {
	return &hublicense.Challenge{Component: captureLicenseComponent,
		Identity: strings.Repeat("a", 64), Operation: "start"}
}

// setLicenseState 改包级许可状态，并在用例结束时还原，避免污染同包其它用例。
func setLicenseState(t *testing.T, build bool, run func() *license.DesktopRun) {
	t.Helper()
	SetBuildLicense(build)
	SetLicenseRunProvider(run)
	t.Cleanup(func() {
		SetBuildLicense(false)
		SetLicenseRunProvider(nil)
	})
}

// 正式包程序 + 正式包助手，但探针的 ctx 来自 context.Background()：
// 必须靠注入的运行许可认出来，不能判成「当前程序不带许可（开发构建）」。
func TestDialUsesInjectedLicenseRun(t *testing.T) {
	setLicenseState(t, true, func() *license.DesktopRun { return &license.DesktopRun{} })
	// 助手发的是 renew 的 challenge，正式路径会走到 grantLicense 再以「版本不匹配」
	// 拒绝。断言这一点就够：许可判定放行了，才轮得到签名环节。
	path := licensedHelper(t, &hublicense.Challenge{Component: captureLicenseComponent,
		Identity: strings.Repeat("a", 64), Operation: "renew"})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	client, err := dialControl(ctx, path, uint32(os.Getuid()))
	if client != nil {
		client.conn.Close()
	}
	if IsLicenseMismatch(err) {
		t.Fatalf("带许可的程序不该被判成开发构建：%v", err)
	}
	if IsLicenseNotActive(err) {
		t.Fatalf("注入了运行许可，不该报「尚未生效」：%v", err)
	}
	if !errors.Is(err, ErrHelperIncompatible) {
		t.Fatalf("应进入签名环节并以版本不匹配结束，实际 %v", err)
	}
}

// 构建带许可、但这次运行还没拿到：给可等待的错误，而不是让人去重装助手。
func TestDialReportsNotActiveLicense(t *testing.T) {
	setLicenseState(t, true, nil)
	path := licensedHelper(t, startChallenge())

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	client, err := dialControl(ctx, path, uint32(os.Getuid()))
	if client != nil {
		client.conn.Close()
	}
	if !errors.Is(err, ErrLicenseNotActive) {
		t.Fatalf("应返回 ErrLicenseNotActive，实际 %v", err)
	}
	if IsLicenseMismatch(err) {
		t.Fatal("「尚未生效」不该归到配置不匹配：那条会被自动恢复当成永久失败")
	}
	if !strings.Contains(err.Error(), "许可生效后会自动重试") {
		t.Fatalf("错误里要写清会自动重试：%v", err)
	}
}

// 开发构建 + 正式包助手：仍是配置不匹配，行为不能被上一条改掉。
func TestDialKeepsDevBuildMismatch(t *testing.T) {
	setLicenseState(t, false, nil)
	path := licensedHelper(t, startChallenge())

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	client, err := dialControl(ctx, path, uint32(os.Getuid()))
	if client != nil {
		client.conn.Close()
	}
	if !errors.Is(err, ErrHelperLicenseMismatch) {
		t.Fatalf("开发构建应返回 ErrHelperLicenseMismatch，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "开发构建") {
		t.Fatalf("错误里要点明是开发构建：%v", err)
	}
}

// 探测不能替用户签名：零值 DesktopRun 一签名就会 panic，所以「探测不崩」
// 本身就是「没有走到 grantLicense」的证明。
func TestProbeSkipsLicenseGrant(t *testing.T) {
	setLicenseState(t, true, func() *license.DesktopRun { return &license.DesktopRun{} })
	path := licensedHelper(t, startChallenge())

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	client, err := dialProbe(ctx, path, uint32(os.Getuid()))
	if client != nil {
		client.close()
	}
	if err != nil {
		t.Fatalf("探测不该失败：%v", err)
	}
}
