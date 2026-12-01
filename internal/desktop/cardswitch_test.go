package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
)

// 点真实卡片上的开关，磁盘上的配置必须跟着变；这正对应用户的
// 「关掉应用 → 退出 → 重开又全部启用」。
func TestAppCardSwitchWritesDisk(t *testing.T) {
	a := catalogTestApp(t)
	waitDesktopCatalog(t, a)
	service := a.catalogPage().Entries[0].Services[0]
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Padding(10).Children(func() { a.gatewayServiceRow(c, service) })
	}, 900, 300)
	tt.Frame()
	if err := tt.Click("切换服务 " + service.PointID + "/" + service.ID); err != nil {
		t.Fatalf("click switch: %v", err)
	}
	tt.Frame()

	raw, err := os.ReadFile(filepath.Join(a.dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var disk model.Config
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatal(err)
	}
	p := disk.Find(service.PointID)
	if p == nil || !p.AppDisabled(service.ID) {
		t.Fatalf("点击后磁盘上没有停用记录：%+v", p)
	}
}
