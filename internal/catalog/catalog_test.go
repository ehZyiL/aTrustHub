package catalog

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/library"
)

func sample(t testing.TB) Input {
	t.Helper()
	d, err := library.New()
	if err != nil {
		t.Fatal(err)
	}
	d.Local.PointBindings = []library.PointBinding{{PointRef: "ref-one", LocalPointID: "point-one"}, {PointRef: "ref-two", LocalPointID: "point-two"}}
	if err := d.Apply(library.Mutation{Operation: "site.upsert", ID: "site", Name: "工作门户", URL: "https://portal.test/", PointRef: "ref-one", Favorite: true}, 100); err != nil {
		t.Fatal(err)
	}
	if err := d.Apply(library.Mutation{Operation: "recent.opened", ActionID: "open", URL: "https://portal.test/", PointRef: "ref-one", OpenedAt: 101}, 101); err != nil {
		t.Fatal(err)
	}
	return Input{Library: d, Points: []Point{{ID: "point-one", Name: "总部", Online: true}, {ID: "point-two", Name: "分部", Online: true}}, Services: []Service{
		{ID: "web-a", Name: "门户一", URL: "https://portal.test/", PointID: "point-one", Generation: 1, ResourceVersion: "v1", Tags: []string{"办公"}},
		{ID: "web-b", Name: "门户二", URL: "https://portal.test:443/", PointID: "point-one", Generation: 1, ResourceVersion: "v1", Disabled: true},
		{ID: "other-gateway", Name: "门户三", URL: "https://portal.test/", PointID: "point-two", Generation: 1, ResourceVersion: "v1"},
		{ID: "database", Name: "Database", PointID: "point-one", Generation: 1, ResourceVersion: "v1", Addresses: []string{"db.test:5432"}},
	}}
}

func TestDedupRetainsAllActionsAndGatewayIdentity(t *testing.T) {
	input := sample(t)
	index := Build(input)
	page := index.Search(Query{})
	if page.Total != 3 {
		t.Fatal("wrong display merge", page.Total)
	}
	if page.Incomplete || page.Truncated {
		t.Fatal("complete input marked incomplete or truncated", page)
	}
	first := page.Entries[0]
	if first.Name != "工作门户" || len(first.Services) != 2 || len(first.Saved) != 1 || len(first.Recents) != 1 {
		t.Fatal("merged entry lost source actions", first)
	}
	if first.Services[0].ID == first.Services[1].ID {
		t.Fatal("lost service identity")
	}
	if index.Search(Query{Filter: "favorites"}).Total != 1 || index.Search(Query{Filter: "recent"}).Total != 1 || index.Search(Query{Filter: "services"}).Total != 3 {
		t.Fatal("source filtering")
	}
	if index.Search(Query{Enabled: "off"}).Total != 1 {
		t.Fatal("disabled service omitted from merged row")
	}
	first.Services[0].Name = "mutated"
	input.Services[0].Tags[0] = "mutated"
	if index.Search(Query{Text: "办公"}).Total != 1 {
		t.Fatal("input aliases index")
	}
	if index.Search(Query{}).Entries[0].Services[0].Name == "mutated" {
		t.Fatal("query result aliases index")
	}
}

func TestOfflineSitesNonWebAndSearchFields(t *testing.T) {
	input := sample(t)
	index := Build(input)
	for _, q := range []string{"  DATABASE ", "db.test", "总部 办公", "工作门户", "门户二"} {
		if got := index.Search(Query{Text: q}); got.Total != 1 {
			t.Fatalf("%q: %d", q, got.Total)
		}
	}
	if got := index.Search(Query{Text: "database"}).Entries[0]; got.URL != "" {
		t.Fatal("database was guessed as a Web service")
	}
	input.Services = nil
	input.Points[0].Online = false
	page := Build(input).Search(Query{Text: "portal"})
	if page.Total != 1 || page.Entries[0].Online || !page.Entries[0].Favorite {
		t.Fatal("offline bookmark disappeared")
	}
	input.Library.Local.PointBindings = nil
	if got := Build(input).Search(Query{}).Entries[0]; got.PointID != "" {
		t.Fatal("unbound site selected a local point")
	}
}

func TestRankingPaginationAndIncompleteSummaries(t *testing.T) {
	input := sample(t)
	input.Services = append(input.Services, Service{ID: "exact", PointID: "point-one", Name: "portal item", Description: strings.Repeat("x", 4000)}, Service{ID: "prefix", PointID: "point-one", Name: "portal item next"})
	index := Build(input)
	page := index.Search(Query{Text: "portal item", Limit: 1})
	if page.Entries[0].Name != "portal item" || page.NextOffset != 1 || !page.Incomplete || !page.Truncated {
		t.Fatal("rank/page/incomplete mismatch", page)
	}
	second := index.Search(Query{Text: "portal item", Offset: page.NextOffset, Limit: 1})
	if second.Entries[0].Name != "portal item next" {
		t.Fatal("prefix rank not ahead of favorites")
	}
	if absent := index.Search(Query{Text: "absent"}); !absent.Incomplete || !absent.Truncated {
		t.Fatal("no-result lost incomplete or truncation marker")
	}
	if !reflect.DeepEqual(page, index.Search(Query{Text: "portal item", Limit: 1})) {
		t.Fatal("nondeterministic search")
	}
}

func TestUnboundGatewaysNeverMergeByURLAlone(t *testing.T) {
	input := sample(t)
	input.Library.Local.PointBindings = nil
	input.Services = input.Services[:3]
	page := Build(input).Search(Query{})
	if page.Total != 3 {
		t.Fatal("unbound gateway merged with bookmark or another gateway", page.Total)
	}
}

func TestSeparateServicesKeepGatewayRowsAndWebsiteHistory(t *testing.T) {
	input := sample(t)
	input.SeparateServices = true
	index := Build(input)
	sites := index.Search(Query{Filter: "sites"})
	services := index.Search(Query{Filter: "services"})
	if sites.Total != 1 || len(sites.Entries[0].Services) != 0 || len(sites.Entries[0].Recents) != 1 || services.Total != 4 {
		t.Fatal("section boundaries lost website history or service identities", sites, services)
	}
	for _, entry := range services.Entries {
		if len(entry.Services) != 1 || len(entry.Saved) != 0 || len(entry.Recents) != 0 || entry.Name != entry.Services[0].Name {
			t.Fatal("gateway row borrowed personal website metadata", entry)
		}
	}
	if got := index.Search(Query{Filter: "services", Enabled: "on"}); got.Total != 3 {
		t.Fatal("enabled filter failed", got)
	}
}

func loadInput(t testing.TB, excess int) Input {
	input := sample(t)
	input.Services = nil
	for point := range 4 {
		for i := range MaxServicesPerPoint {
			input.Services = append(input.Services, Service{ID: fmt.Sprintf("service-%d", i), PointID: fmt.Sprintf("point-%d", point), Name: fmt.Sprintf("业务服务 %d", i), Description: "业务访问入口", URL: fmt.Sprintf("https://portal-%d.test/%d", point, i), Generation: 3, ResourceVersion: "current"})
		}
	}
	for i := range excess {
		input.Services = append(input.Services, Service{ID: fmt.Sprintf("overflow-%d", i), PointID: "point-extra", Name: "overflow"})
	}
	return input
}

func TestServiceCapacityIsExplicit(t *testing.T) {
	index := Build(loadInput(t, 1))
	page := index.Search(Query{Filter: "services", Limit: 64})
	if page.Total != MaxServices || len(page.Entries) != 64 || !page.Incomplete || !page.Truncated {
		t.Fatal("capacity silently truncated", page.Total)
	}
	input := sample(t)
	input.Services = nil
	for i := range MaxServicesPerPoint + 1 {
		input.Services = append(input.Services, Service{ID: fmt.Sprintf("per-point-%d", i), PointID: "point-one", Name: "服务", Generation: 1, ResourceVersion: "v1"})
	}
	page = Build(input).Search(Query{Filter: "services", Limit: 1})
	if page.Total != MaxServicesPerPoint || !page.Incomplete || !page.Truncated {
		t.Fatal("per-point capacity silently truncated", page.Total)
	}
}

func TestIncompleteAndTruncatedAreDistinct(t *testing.T) {
	input := sample(t)
	input.Incomplete = true
	page := Build(input).Search(Query{})
	if !page.Incomplete || page.Truncated {
		t.Fatal("recoverable incomplete was marked truncated", page)
	}
	input = sample(t)
	input.Truncated = true
	page = Build(input).Search(Query{})
	if !page.Incomplete || !page.Truncated {
		t.Fatal("input truncation was not surfaced", page)
	}
	input = sample(t)
	input.Services = append(input.Services, Service{ID: "bad", PointID: "bad/id", Name: "非法", Generation: 1, ResourceVersion: "v1"})
	page = Build(input).Search(Query{})
	if !page.Incomplete || !page.Truncated {
		t.Fatal("invalid service identity did not mark truncation", page)
	}
}

func BenchmarkBuild16384(b *testing.B) {
	input := loadInput(b, 0)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		Build(input)
	}
}

func BenchmarkSearch16384(b *testing.B) {
	index := Build(loadInput(b, 0))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		index.Search(Query{Text: "业务 120", Limit: 32})
	}
}
