package desktop

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

type authenticationAnswer struct {
	value string
	err   error
}
type authenticationRequest struct {
	name      string
	challenge vpn.Challenge
	ctx       context.Context
	answer    chan authenticationAnswer
	refreshed chan authenticationRefresh
}

type authenticationRefresh struct {
	image []byte
	err   error
}
type authenticationDraft struct {
	request    *authenticationRequest
	open       bool
	value      string
	image      ui.ImageSource
	err        string
	refreshing bool
}

func (a *app) requestAuthentication(ctx context.Context, name string, ch vpn.Challenge) (string, error) {
	select {
	case a.loginSem <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-a.loginSem }()
	if ch.Kind == "captcha" {
		if err := validateCaptchaImage(ch.Image); err != nil {
			return "", err
		}
	}
	r := &authenticationRequest{name: name, challenge: ch, ctx: ctx, answer: make(chan authenticationAnswer, 1), refreshed: make(chan authenticationRefresh, 1)}
	a.authMu.Lock()
	a.authRequest = r
	a.authMu.Unlock()
	a.invalidate()
	defer func() {
		a.authMu.Lock()
		if a.authRequest == r {
			a.authRequest = nil
		}
		a.authMu.Unlock()
		a.invalidate()
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case reply := <-r.answer:
		return reply.value, reply.err
	}
}

func (a *app) authenticationView(c *ui.Context) {
	a.authMu.Lock()
	r := a.authRequest
	a.authMu.Unlock()
	if r == nil {
		a.authDraft = authenticationDraft{}
		return
	}
	if a.authDraft.request != r {
		a.authDraft = authenticationDraft{request: r, open: true}
		if len(r.challenge.Image) != 0 {
			a.authDraft.image, _ = ui.DecodeBitmap(r.challenge.Image)
		}
	}
	d := &a.authDraft
	for {
		select {
		case refreshed := <-r.refreshed:
			d.refreshing = false
			if refreshed.err != nil {
				d.err = refreshed.err.Error()
				continue
			}
			if err := validateCaptchaImage(refreshed.image); err != nil {
				d.err = err.Error()
				continue
			}
			bitmap, err := ui.DecodeBitmap(refreshed.image)
			if err != nil {
				d.err = "网关返回的验证码图片无法显示"
				continue
			}
			d.image, d.err = bitmap, ""
		default:
			goto refreshQueueDrained
		}
	}
refreshQueueDrained:
	answer := func(value string, err error) {
		select {
		case r.answer <- authenticationAnswer{value, err}:
		default:
		}
		d.value, d.image, d.open = "", nil, false
	}
	if !d.open {
		answer("", context.Canceled)
		return
	}
	ui.Modal(c, &d.open, func() {
		ui.Column(c).Width(a.dialogWidth(dialogNarrow)).Gap(12).Children(func() {
			dialogHeader(c, "完成认证", r.name+" · 验证码仅用于当前登录，不会保存")
			if tip := strings.TrimSpace(r.challenge.Tip); tip != "" {
				ui.Text(c, tip).FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted)
			}
			label := "动态口令"
			switch r.challenge.Kind {
			case "sms":
				label = "短信验证码"
			case "captcha":
				label = "图形验证码"
			case "radius":
				label = "认证验证码"
			case "device":
				label = "设备验证码"
			}
			if d.image != nil {
				if r.challenge.Refresh != nil {
					imageButton := ui.ButtonBase(c).Size(240, 100).Padding(0).Label("点击刷新验证码").Tooltip("点击刷新验证码").Cursor(ui.CursorPointer)
					imageButton.Children(func() { ui.Image(c, d.image).Size(240, 100) })
					if imageButton.Clicked() && !d.refreshing {
						d.refreshing, d.err, d.value = true, "", ""
						go func() {
							image, err := r.challenge.Refresh(r.ctx)
							select {
							case r.refreshed <- authenticationRefresh{image: image, err: err}:
							case <-r.ctx.Done():
							}
							a.invalidate()
						}()
					}
					if d.refreshing {
						ui.Text(c, "正在获取新验证码…").FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted)
					} else {
						ui.Text(c, "看不清？点击图片刷新").FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted)
					}
				} else {
					ui.Image(c, d.image).Size(240, 100)
				}
				if d.err != "" {
					ui.Text(c, d.err).FontSize(fontSizeMeta).TextColor(c.Theme().Danger)
				}
			}
			ui.Field(c, label, func() { ui.TextInput(c, &d.value).Placeholder("请输入当前验证码") })
			ui.Text(c, "关闭弹窗将取消本次连接。").FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted)
			dialogFooter(c, func() {
				ui.Row(c).Grow(1)
				if ui.Button(c, "取消认证").FontSize(fontSizeMeta).Clicked() {
					answer("", context.Canceled)
				}
				if ui.PrimaryButton(c, "提交验证码").FontSize(fontSizeMeta).
					Disabled(strings.TrimSpace(d.value) == "").Clicked() {
					answer(strings.TrimSpace(d.value), nil)
				}
			})
		})
	})
	if !d.open {
		answer("", context.Canceled)
	}
}

func validateCaptchaImage(data []byte) error {
	if len(data) == 0 || len(data) > 512<<10 {
		return errors.New("网关返回的验证码图片无法显示")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
		return errors.New("网关返回的验证码图片无法显示")
	}
	return nil
}
