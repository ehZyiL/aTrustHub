//go:build !linux

package desktop

// wireCaptureLicense 只在 Linux 有意义：应用接管助手只在 Linux 上有许可握手。
func (a *app) wireCaptureLicense() {}
