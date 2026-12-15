package desktop

import "github.com/egoist/mygo/ui"

// 样式基准（实现侧的单一来源）：字号 6 档、圆角 4 档、间距主尺度 4/8/12/16。
// view.go 顶部的「样式基准」注释与这里保持一致。
const (
	fontSizeMeta    = 12 // 元信息、计数、辅助说明
	fontSizeBody    = 13 // 正文与关键值
	fontSizeSection = 14 // 分组/小节标题
	fontSizeTitle   = 15 // 区块与弹窗标题、品牌名
	fontSizeLead    = 18 // 强调数字/标题
	fontSizeDisplay = 20 // 页面主标题
)

// 圆角四档：8 控件与色块、12 卡片与面板、999 胶囊、圆点随尺寸取半。
const (
	radiusControl = 8
	radiusCard    = 12
	radiusPill    = 999
)

// selectWidth 是所有下拉框的统一宽度：保持左对齐和紧凑，不在表单里铺满整行。
const selectWidth float32 = 140

// divider 画一条横向发丝分隔线：比控件描边 t.Border 更轻，用主题的
// hairline 色，避免所有分隔线跟着控件描边一起变重。
func divider(c *ui.Context) {
	ui.Row(c).Height(1).Background(hairline(c.Theme()))
}

// dotMark 画一个圆点：半径始终随尺寸取半，避免各处手写不同的小圆角。
func dotMark(c *ui.Context, size float32, color ui.Color) ui.Element {
	return ui.Row(c).Size(size, size).Radius(size / 2).Background(color)
}
