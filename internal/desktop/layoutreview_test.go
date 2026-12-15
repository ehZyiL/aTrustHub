package desktop

import (
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
)

// freePorts 让内核分配 n 个当前空闲的回环端口。
func freePorts(t *testing.T, n int) []int {
	t.Helper()
	listeners := make([]net.Listener, 0, n)
	defer func() {
		for _, ln := range listeners {
			ln.Close()
		}
	}()
	ports := make([]int, 0, n)
	for i := 0; i < n; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("找一个空闲端口失败: %v", err)
		}
		listeners = append(listeners, ln)
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	return ports
}

// layoutApp 造一个带两个接入点和三个本机项目的应用，供布局检查使用。
func layoutApp(t *testing.T) *app {
	t.Helper()
	a := testApp(t)
	// 端口必须自选：默认的 1080/1081 会和本机正常运行的实例相同，
	// 于是「开着应用跑测试」会变成三个假失败（TCP 端口已被占用）。
	ports := freePorts(t, 4)
	var ids []string
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Settings.AggregatePort = ports[0]
		for i, p := range []model.AccessPoint{
			{Name: "公司主网关", Server: "atrust.corp.example", Port: 443, Username: "alice", AuthMode: string(model.AuthModePassword), InPool: true},
			{Name: "办公网线路", Server: "ec.corp.example", Port: 443, Username: "bob", AuthMode: string(model.AuthModePassword), InPool: true},
			{Name: "浙江大学网关", Server: "vpn.zju.edu.cn", Port: 443, Protocol: model.ProtocolEasyConnect, AuthMode: string(model.AuthModePassword)},
		} {
			p.SocksPort = ports[i+1]
			ids = append(ids, cfg.Add(p).ID)
		}
		cfg.LocalApps = append(cfg.LocalApps,
			model.LocalApp{ID: model.NewID(), Name: "生产报表数据库", PointID: ids[0], Mode: model.LocalAppTCPForward, RemoteAddress: "10.200.15.88:3306", ListenPort: 3306},
			model.LocalApp{ID: model.NewID(), Name: "OA 协同审批门户", PointID: ids[0], Mode: model.LocalAppBrowser, URL: "https://oa.corp.example"},
			model.LocalApp{ID: model.NewID(), Name: "内网 GitLab", PointID: ids[1], Mode: model.LocalAppBrowser, URL: "https://gitlab.corp"},
		)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.mgr.Apply(a.cfg)
	for _, id := range ids {
		if err := a.store.SetPassword(id, "pw"); err != nil {
			t.Fatal(err)
		}
	}
	a.mgr.Connect(ids[0])
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if online, _, _ := a.mgr.Counts(); online >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.sysProxyOn.Store(true)
	return a
}

// 每个页面在常见窗口尺寸下，关键元素都必须落在窗口内：越界就是被裁掉，
// 这正是“布局不规范”最容易漏掉的一种。
func TestLayoutBoundsWithinWindow(t *testing.T) {
	a := layoutApp(t)
	labels := map[int][]string{
		0: {"接入点", "统一入口", "添加接入点"},
		1: {a.pages()[1].Label, "搜索网站和服务", "筛选内网服务", "收藏与最近使用"},
		3: {"本机软件", "搜索本机项目", "添加项目", "公司主网关", "办公网线路"},
	}
	sizes := []struct{ w, h int }{{1120, 780}, {880, 560}, {1440, 900}, {720, 520}}
	for _, size := range sizes {
		for tab, want := range labels {
			a.tab = tab
			tt := ui.NewTester(a.view, size.w, size.h)
			tt.Frame()
			for _, label := range want {
				r, ok := tt.Find(label)
				if !ok {
					t.Errorf("%dx%d tab %d: 找不到 %q", size.w, size.h, tab, label)
					continue
				}
				if r.X < -0.5 || r.Y < -0.5 ||
					r.X+r.W > float32(size.w)+0.5 || r.Y+r.H > float32(size.h)+0.5 {
					t.Errorf("%dx%d tab %d: %q 越出窗口 rect=%+v", size.w, size.h, tab, label, r)
				}
			}
			// 搜索框是固定宽度控件，窗口变窄也不该被挤细，否则输入区就不堪用了。
			if tab == 3 {
				if r, ok := tt.Find("搜索本机项目"); ok && r.W < 220 {
					t.Errorf("%dx%d: 搜索框被挤到 %.1f（应 ≥220）", size.w, size.h, r.W)
				}
			}
		}
	}
}

func TestAccessPointActionsFitMinimumWindow(t *testing.T) {
	a := layoutApp(t)
	tt := ui.NewTester(a.view, 720, 520)
	tt.Frame()
	summary, hasSummary := tt.Find("统一入口")
	if !hasSummary || summary.W <= 0 || summary.H <= 0 || summary.X < 0 || summary.Y < 0 ||
		summary.X+summary.W > 720.5 || summary.Y+summary.H > 520.5 {
		t.Fatalf("摘要栏在最小窗口不可见：found=%v rect=%+v", hasSummary, summary)
	}
	for _, label := range []string{
		"添加接入点",
		"接管方式",
	} {
		r, ok := tt.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > 720.5 || r.Y+r.H > 520.5 {
			t.Errorf("%q 在最小窗口不可见：found=%v rect=%+v", label, ok, r)
		}
	}
	tt.Scroll(400, 370, 0, 1200)
	tt.Frame()
	scrolled, hasScrolled := tt.Find("统一入口")
	if !hasScrolled || scrolled != summary {
		t.Errorf("摘要栏应固定在顶部不随列表滚动：before=%+v after=%+v", summary, scrolled)
	}
	if r, ok := tt.Find("登录 浙江大学网关"); !ok || r.W <= 0 || r.H <= 0 ||
		r.X < 0 || r.Y < 0 || r.X+r.W > 720.5 || r.Y+r.H > 520.5 {
		t.Errorf("滚动后应能操作靠后的接入点：found=%v rect=%+v", ok, r)
	} else if r.Y < summary.Y+summary.H {
		t.Errorf("滚动后的列表项与摘要栏重叠：login=%+v summary=%+v", r, summary)
	}
}

func TestPointsSummaryBarFitsWithoutOverlap(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{{"wide", 1120, 780}, {"minimum", 720, 520}} {
		t.Run(size.name, func(t *testing.T) {
			a := layoutApp(t)
			tt := ui.NewTester(a.view, size.w, size.h)
			tt.Frame()
			summary, ok := tt.Find("统一入口")
			if !ok || summary.W <= 0 || summary.H <= 0 || summary.X < 0 || summary.Y < 0 ||
				summary.X+summary.W > float32(size.w)+0.5 || summary.Y+summary.H > float32(size.h)+0.5 {
				t.Fatalf("摘要栏越界：found=%v rect=%+v", ok, summary)
			}
			action, ok := tt.Find("代理浏览器 公司主网关")
			if !ok || action.W <= 0 || action.H <= 0 || action.X < 0 || action.Y < 0 ||
				action.X+action.W > float32(size.w)+0.5 || action.Y+action.H > float32(size.h)+0.5 {
				t.Fatalf("接入点操作越界：found=%v rect=%+v", ok, action)
			}
			if summary.Y+summary.H > action.Y+0.5 {
				t.Fatalf("摘要栏与页面列表重叠：summary=%+v action=%+v", summary, action)
			}
		})
	}
}

// 设置页是整页多 tab：每个分区的关键控件都必须在窗口内。
func TestSettingsPageFitsWindow(t *testing.T) {
	a := layoutApp(t)
	sections := map[int][]string{
		settingGeneral: {"设置", "显示与主题", "颜色模式", "主题配色", "经典蓝白", "极客森绿", "柔和紫灰"},
		settingNetwork: {"网络与接管", "选择接管方式", "状态与日志", "当前接管：系统代理"},
		settingLogs:    {"日志", "日志分类", "TUN／接管", "复制筛选结果", "清空筛选结果"},
		settingAbout:   {"关于", "版本与链接", "项目主页", "打开数据目录", "退出应用"},
	}
	for _, size := range []struct{ w, h int }{{1120, 780}, {880, 560}} {
		for section, want := range sections {
			a.settings.open = false
			a.openSettingsAt(section)
			tt := ui.NewTester(a.view, size.w, size.h)
			tt.Frame()
			for _, label := range want {
				r, ok := tt.Find(label)
				if !ok {
					t.Errorf("%dx%d 设置分区 %d: 找不到 %q", size.w, size.h, section, label)
					continue
				}
				if r.X < -0.5 || r.Y < -0.5 ||
					r.X+r.W > float32(size.w)+0.5 || r.Y+r.H > float32(size.h)+0.5 {
					t.Errorf("%dx%d 设置分区 %d: %q 越出窗口 rect=%+v", size.w, size.h, section, label, r)
				}
			}
			if section == settingGeneral {
				tt.Scroll(400, 380, 0, 800)
				tt.Frame()
				for _, label := range []string{"监听地址", "统一入口端口", "分流模式"} {
					if r, ok := tt.Find(label); !ok || r.W <= 0 || r.H <= 0 {
						t.Errorf("%dx%d 设置滚动后找不到 %q：found=%v rect=%+v", size.w, size.h, label, ok, r)
					}
				}
			}
		}
	}
}

// 弹窗在最小窗口下也要完整：标题在上、页脚按钮在下，且都落在窗口内。
func TestDialogFitsWindow(t *testing.T) {
	a := layoutApp(t)
	a.tab = 3
	a.openLocalAppEditor(a.cfg.LocalApps[0].ID)
	tt := ui.NewTester(a.view, 880, 560)
	tt.Frame()
	title, ok := tt.Find("编辑本机项目")
	if !ok {
		t.Fatalf("弹窗标题缺失；texts = %v", tt.Texts())
	}
	for _, label := range []string{"保存本机项目", "取消本机项目", "删除项目"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Errorf("页脚按钮 %q 缺失", label)
			continue
		}
		if r.Y+r.H > float32(560) {
			t.Errorf("页脚按钮 %q 越出窗口：%+v", label, r)
		}
		if r.Y <= title.Y {
			t.Errorf("页脚按钮 %q 没有排到标题下方：%+v title=%+v", label, r, title)
		}
	}
	if a.localEditor.err != "" {
		t.Fatalf("打开编辑器失败：%s", a.localEditor.err)
	}
}

// 项目行名是独立的编辑入口；点行内的启动按钮不应顺带打开编辑器。
func TestLocalAppRowClickOpensEditor(t *testing.T) {
	a := layoutApp(t)
	a.tab = 3
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	if err := tt.Click("编辑项目 生产报表数据库"); err != nil {
		t.Fatalf("点击项目行编辑入口：%v", err)
	}
	tt.Frame()
	if !a.localEditor.open || a.localEditor.id == "" {
		t.Fatalf("点行没有打开编辑器：open=%v id=%q", a.localEditor.open, a.localEditor.id)
	}
	a.localEditor.open = false

	tt2 := ui.NewTester(a.view, 1120, 780)
	tt2.Frame()
	if err := tt2.Click("启动 OA 协同审批门户"); err != nil {
		t.Fatalf("点击行内启动：%v", err)
	}
	tt2.Frame()
	if a.localEditor.open {
		t.Fatalf("点行内启动按钮不应打开编辑器")
	}
}

// 分组头点击折叠的行为在两处页面一致：资源分组与项目分组都要能收起、能展开。
func TestGroupHeadersToggle(t *testing.T) {
	a := layoutApp(t)
	for _, tc := range []struct {
		tab    int
		header string
		inside string
	}{
		{1, "公司主网关", "部门管理系统"},
		{3, "办公网线路", "内网 GitLab"},
	} {
		a.tab = tc.tab
		if tc.tab == 1 {
			waitDesktopCatalog(t, a)
		}
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText(tc.inside) {
			t.Fatalf("tab %d: 展开状态缺少 %q", tc.tab, tc.inside)
		}
		if err := tt.Click("折叠 " + tc.header); err != nil {
			t.Fatalf("tab %d: 点击分组头 %q: %v", tc.tab, tc.header, err)
		}
		tt.Frame()
		if tt.HasText(tc.inside) {
			t.Errorf("tab %d: 收起后仍显示 %q", tc.tab, tc.inside)
		}
		if err := tt.Click("展开 " + tc.header); err != nil {
			t.Fatalf("tab %d: 再次点击分组头 %q: %v", tc.tab, tc.header, err)
		}
		tt.Frame()
		if !tt.HasText(tc.inside) {
			t.Errorf("tab %d: 展开后缺少 %q", tc.tab, tc.inside)
		}
	}
}
