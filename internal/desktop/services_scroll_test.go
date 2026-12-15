package desktop

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/library"
)

func TestServicesScrollbarLeavesWebsiteMenuClickable(t *testing.T) {
	for _, size := range []struct{ w, h int }{{720, 520}, {880, 560}, {1120, 780}} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dx%d/dark=%v", size.w, size.h, dark), func(t *testing.T) {
				a := catalogTestApp(t)
				a.tab = 1
				for i := 0; i < 24; i++ {
					if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: fmt.Sprintf("scroll-%02d", i), Name: fmt.Sprintf("Scroll website %02d", i), URL: fmt.Sprintf("https://scroll-%d.test/", i)}) {
						t.Fatal("save")
					}
				}
				waitDesktopCatalog(t, a)
				tt := ui.NewTester(a.view, size.w, size.h)
				tt.SetDark(dark)
				site := a.librarySnapshot().Shared.Sites[0]
				r, ok := tt.Find("网站操作 " + site.ID)
				if !ok {
					t.Fatal("missing website menu")
				}
				// Hover shows the overlay scrollbar. The right edge of the visible
				// website button must still open its menu rather than move the scrollbar.
				x, y := r.X+r.W-1, r.Y+r.H/2
				tt.Move(x, y)
				tt.ClickAt(x, y)
				if _, ok := tt.Find("编辑网站"); !ok {
					t.Fatalf("scrollbar intercepted the website menu at (%v, %v), button=%+v", x, y, r)
				}
			})
		}
	}
}

func TestServicesScrollbarDragKeepsControlsAndFooterSeparate(t *testing.T) {
	a := catalogTestApp(t)
	a.tab = 1
	for i := 0; i < 24; i++ {
		if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: fmt.Sprintf("scroll-%02d", i), Name: fmt.Sprintf("Scroll website %02d", i), URL: fmt.Sprintf("https://scroll-%d.test/", i)}) {
			t.Fatal("save")
		}
	}
	waitDesktopCatalog(t, a)
	opened := stubProxyBrowser(t)
	tt := ui.NewTester(a.view, 720, 520)
	search, _ := tt.Find("搜索网站和服务")
	filter, _ := tt.Find("筛选内网服务")
	first, _ := tt.Find("网站操作 " + a.librarySnapshot().Shared.Sites[0].ID)
	const bottom float32 = 520 - 8
	// Drag the actual scrollbar in the clear lane from the top to the bottom.
	x, y := search.X+search.W-7, filter.Y+filter.H+20
	tt.Move(x, y)
	tt.Press(x, y)
	tt.Move(x, bottom-24)
	tt.Release(x, bottom-24)
	if moved, _ := tt.Find("网站操作 " + a.librarySnapshot().Shared.Sites[0].ID); moved.Y >= first.Y {
		t.Fatal("scrollbar drag did not move the list")
	}
	for label, expected := range map[string]ui.Rect{"搜索网站和服务": search, "筛选内网服务": filter} {
		if actual, ok := tt.Find(label); !ok || actual != expected {
			t.Errorf("scrolling moved fixed control %q: %+v, expected %+v", label, actual, expected)
		}
	}
	page := a.catalogPage()
	selected := -1
	var r ui.Rect
	for i, entry := range page.Entries {
		service := entry.Services[0]
		label := "连接方式 " + service.PointID + "/" + service.ID
		if service.URL != "" {
			label = "打开服务 " + service.PointID + "/" + service.ID
		}
		candidate, ok := tt.Find(label)
		if ok && candidate.W > 0 && candidate.H > 0 && candidate.Y > filter.Y+filter.H && candidate.Y+candidate.H < bottom && candidate.Y > r.Y {
			selected, r = i, candidate
		}
	}
	if selected < 0 {
		t.Fatal("no gateway action is accessible after dragging to the bottom")
	}
	service := page.Entries[selected].Services[0]
	if r.X+r.W >= search.X+search.W-16 {
		t.Fatalf("gateway action intrudes on scrollbar lane: %+v", r)
	}
	x, y = r.X+r.W-1, r.Y+r.H/2
	tt.Move(x, y)
	tt.ClickAt(x, y)
	if service.URL != "" {
		// Web 服务已登录时直接打开网站，不再经过选择弹窗。
		if a.libraryOpening.open || len(*opened) == 0 || (*opened)[len(*opened)-1] != service.URL {
			t.Fatalf("hovered scrollbar intercepted the visible gateway action: button=%+v click=(%v,%v) opened=%v opening=%+v", r, x, y, *opened, a.libraryOpening)
		}
		return
	}
	if !a.detailOpen || a.catalogDetail == nil || a.catalogDetail.service.ID != service.ID {
		t.Fatalf("hovered scrollbar intercepted the visible gateway action: button=%+v click=(%v,%v) detail=%+v", r, x, y, a.catalogDetail)
	}
}
