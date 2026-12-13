// Package capture 的跨平台错误定义。
//
// 应用接管的实现只在 Linux（助手进程 + systemd socket）；但「助手许可要求与当前
// 程序不一致」这个判断要被桌面主程序用，而桌面主程序是三个平台一起编译的。
// 所以错误值单独放这个没有构建约束的文件里，别把 _linux 文件的符号引进跨平台代码。
package capture

import (
	"errors"
	"strings"
)

// ErrHelperLicenseMismatch 表示「本机装的助手」与「当前运行的程序」在许可要求上
// 对不上：正式包的助手要运行许可，开发构建不带许可。这种组合下每次特权操作都会
// 被助手拒绝，重试没有意义，必须换掉其中一个——所以单独成类错误，好让上层说清楚
// 该怎么做，也让自动恢复不再空转。
var ErrHelperLicenseMismatch = errors.New("接管助手的许可要求与当前程序不一致")

// IsLicenseMismatch 判断一个错误是不是许可要求不匹配。
func IsLicenseMismatch(err error) bool {
	return errors.Is(err, ErrHelperLicenseMismatch)
}

// IsLicenseMismatchText 是同一判断的文本版：控制器把错误压成了字符串。
func IsLicenseMismatchText(text string) bool {
	return strings.Contains(text, ErrHelperLicenseMismatch.Error())
}

// ErrLicenseNotActive 表示程序**在构建时带许可**，但这次运行还没拿到（刚启动、
// 离线、或授权被本机另一个实例占着）。它和 ErrHelperLicenseMismatch 的区别很关键：
// 前者等一会儿就会好，后者换掉其中一个才能好。自动恢复对前者要等待、对后者要暂停，
// 所以不能混成同一个错误——否则启动瞬间的一次探测就会把自动恢复永久停掉。
var ErrLicenseNotActive = errors.New("运行许可尚未生效")

// IsLicenseNotActive 判断一个错误是不是「带许可但尚未生效」。
func IsLicenseNotActive(err error) bool {
	return errors.Is(err, ErrLicenseNotActive)
}

// IsLicenseNotActiveText 是同一判断的文本版：控制器把错误压成了字符串。
func IsLicenseNotActiveText(text string) bool {
	return strings.Contains(text, ErrLicenseNotActive.Error())
}
