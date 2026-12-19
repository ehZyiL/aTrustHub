package desktop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func TestEasyConnectEditorAndAuthModal(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	if a.editor.protocol != "EasyConnect" {
		t.Fatal("new entries must default to EasyConnect")
	}
	a.editor.name, a.editor.address, a.editor.username, a.editor.cred = "test", "https://gateway.invalid", "test", "test-password"
	a.editor.remoteDNS = "10.0.0.53"
	a.editor.internalDomains = "corp.test, internal.test"
	a.saveEditor()
	if a.editor.err != "" {
		t.Fatal(a.editor.err)
	}
	p := a.store.Config().Points[0]
	if p.Protocol != model.ProtocolEasyConnect || len(p.InternalDomains) != 2 {
		t.Fatal("EasyConnect settings not saved")
	}
	a.loginSem = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan string, 1)
	go func() {
		value, _ := a.requestAuthentication(ctx, "test", vpn.Challenge{Kind: "totp", ID: "one"})
		result <- value
	}()
	deadline := time.Now().Add(time.Second)
	for {
		a.authMu.Lock()
		ready := a.authRequest != nil
		a.authMu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no challenge")
		}
		time.Sleep(time.Millisecond)
	}
	tt := ui.NewTester(a.view, 1120, 800)
	if !strings.Contains(strings.Join(tt.Texts(), "|"), "动态口令") {
		t.Fatal("missing auth dialog")
	}
	a.authDraft.value = "test-code"
	tt.Frame()
	if err := tt.Click("提交验证码"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-result:
		if got != "test-code" {
			t.Fatal(got)
		}
	case <-time.After(time.Second):
		t.Fatal("answer not delivered")
	}
	tt.Frame()
	if a.authDraft.value != "" || a.authDraft.request != nil {
		t.Fatal("challenge retained after completion")
	}
}

func TestCaptchaImageClickRefreshesCurrentChallenge(t *testing.T) {
	encodePNG := func(width, height int) []byte {
		var out bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, width, height))
		img.Set(0, 0, color.White)
		if err := png.Encode(&out, img); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	first, second := encodePNG(3, 2), encodePNG(7, 4)
	a := testApp(t)
	a.loginSem = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	refreshed := make(chan struct{}, 1)
	result := make(chan error, 1)
	go func() {
		_, err := a.requestAuthentication(ctx, "test", vpn.Challenge{
			ID: "captcha-1", Kind: "captcha", Image: first,
			Refresh: func(context.Context) ([]byte, error) {
				refreshed <- struct{}{}
				return second, nil
			},
		})
		result <- err
	}()
	deadline := time.Now().Add(time.Second)
	for {
		a.authMu.Lock()
		ready := a.authRequest != nil
		a.authMu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("captcha prompt did not open")
		}
		time.Sleep(time.Millisecond)
	}
	tt := ui.NewTester(a.view, 1120, 800)
	if err := tt.Click("点击刷新验证码"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-refreshed:
	case <-time.After(time.Second):
		t.Fatal("clicking the captcha image did not request a refresh")
	}
	deadline = time.Now().Add(time.Second)
	for {
		tt.Frame()
		width, height := ui.ImageSize(a.authDraft.image)
		if width == 7 && height == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("refreshed image size = %v×%v", width, height)
		}
		time.Sleep(time.Millisecond)
	}
	if err := tt.Click("取消认证"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-result:
	case <-time.After(time.Second):
		t.Fatal("captcha prompt did not close")
	}
}
