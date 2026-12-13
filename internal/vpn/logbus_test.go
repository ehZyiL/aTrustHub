package vpn

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestLogBusClearMatchingPreservesOtherCategoriesAndFile(t *testing.T) {
	bus := NewLogBus(10)
	var file bytes.Buffer
	bus.SetSink(&file)
	bus.Add("app", "runtime")
	bus.Add("capture", "ready")
	bus.Add(AccessOK, "success")
	bus.upsertRoute(AccessFail, "failed", RouteEvent{Target: "service.test:443"})
	before := file.String()
	var notified bool
	bus.SetNotify(func() { notified = true; _ = bus.Tail(0) })
	bus.ClearMatching(func(e LogEntry) bool { return e.Source == AccessFail })
	if got := bus.Tail(0); len(got) != 3 || got[0].Source != "app" || got[1].Source != "capture" || got[2].Source != AccessOK {
		t.Fatalf("clear removed unrelated records: %+v", got)
	}
	if !notified || file.String() != before {
		t.Fatal("clear must notify outside the lock and preserve file evidence")
	}
	bus.ClearAccess()
	if len(bus.Tail(0)) != 2 {
		t.Fatal("clear access removed operational records")
	}
}

func TestLogBusConcurrentSelectiveClear(t *testing.T) {
	bus := NewLogBus(100)
	bus.Add("capture", "preserved")
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			for range 100 {
				bus.Upsert(AccessFail, "repeat")
				bus.ClearMatching(func(e LogEntry) bool { return e.Source == AccessFail })
				_ = bus.Tail(0)
			}
		})
	}
	wg.Wait()
	if got := bus.Tail(0); len(got) != 1 || got[0].Source != "capture" {
		t.Fatalf("concurrent clear lost capture: %+v", got)
	}
}

func TestLogBusFullRetainsOrderAndDeduplicatesRouteEvents(t *testing.T) {
	bus := NewLogBus(3)
	var file bytes.Buffer
	bus.SetSink(&file)
	checkTail := func(want ...string) {
		t.Helper()
		var got []string
		for _, e := range bus.Tail(0) {
			got = append(got, e.Source+":"+e.Line)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("tail = %v, want %v", got, want)
		}
	}
	bus.Add("app", "a\nb")
	bus.upsertRoute("access", "a", RouteEvent{Generation: 1})
	bus.upsertRoute("access", "c", RouteEvent{Generation: 2})
	checkTail("app:b", "access:a", "access:c")
	bus.upsertRoute("access", "a", RouteEvent{Generation: 3})
	checkTail("app:b", "access:c", "access:a")
	entry := bus.Tail(1)[0]
	if entry.Route == nil || entry.Route.Generation != 3 {
		t.Fatalf("latest duplicate did not refresh the route event: %+v", entry.Route)
	}
	if count := strings.Count(file.String(), "[access] a\n"); count != 1 {
		t.Fatalf("duplicate wrote %d log lines, want 1", count)
	}
	bus.Add("app", "d\ne")
	bus.upsertRoute("access", "f", RouteEvent{Generation: 4})
	checkTail("app:d", "app:e", "access:f")
	bus.upsertRoute("access", "a", RouteEvent{Generation: 5})
	checkTail("app:e", "access:f", "access:a")
	if count := strings.Count(file.String(), "[access] a\n"); count != 2 {
		t.Fatalf("entry was not logged again after eviction: got %d lines, want 2", count)
	}
}

// 文件写移到锁外后，跨 goroutine 的批次顺序可能互换（见 writeSink 注释），
// 但「单次 Add 内部的多行仍连续」这条保证必须保住：writeSink 在同一个
// sinkMu 持有期内写完一整批。这条测试盯的就是它——如果以后有人把
// writeSink 改成逐行调用，这里会红。
func TestLogBusBatchStaysContiguous(t *testing.T) {
	const writers, rounds = 8, 20
	bus := NewLogBus(writers * rounds * 2)
	var file bytes.Buffer
	bus.SetSink(&file)

	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for range rounds {
				// 一次 Add 写两行：它们必须相邻落盘。
				bus.Add("app", fmt.Sprintf("batch-%d-head\nbatch-%d-tail", i, i))
			}
		}(i)
	}
	wg.Wait()

	payloads := make([]string, 0, writers*rounds*2)
	for _, line := range strings.Split(strings.TrimRight(file.String(), "\n"), "\n") {
		idx := strings.Index(line, "[app] ")
		if idx < 0 {
			t.Fatalf("malformed log line: %q", line)
		}
		payloads = append(payloads, line[idx+len("[app] "):])
	}
	if len(payloads) != writers*rounds*2 {
		t.Fatalf("wrote %d lines, want %d", len(payloads), writers*rounds*2)
	}
	// 每一行 head 后面必须紧跟着同批的 tail；不要求批次之间的相对顺序。
	for i := 0; i < len(payloads); i += 2 {
		if !strings.HasSuffix(payloads[i], "-head") {
			t.Fatalf("batch starts with %q at %d: batch was split", payloads[i], i)
		}
		want := strings.TrimSuffix(payloads[i], "-head") + "-tail"
		if payloads[i+1] != want {
			t.Fatalf("batch split: %q followed by %q, want %q", payloads[i], payloads[i+1], want)
		}
	}
}

func TestLogBusTailMatchingFiltersBeforeCopy(t *testing.T) {
	bus := NewLogBus(50)
	for i := range 10 {
		if i%3 == 1 {
			bus.upsertRoute(AccessFail, fmt.Sprintf("fail-%d", i), RouteEvent{Target: fmt.Sprintf("h%d.test:443", i)})
			continue
		}
		bus.Add("app", fmt.Sprintf("line-%d", i))
	}
	// 失败记录在 i=1/4/7，最后两条是 fail-4 与 fail-7。
	got := bus.TailMatching(2, func(e LogEntry) bool { return e.Source == AccessFail })
	if len(got) != 2 || got[0].Line != "fail-4" || got[1].Line != "fail-7" {
		t.Fatalf("TailMatching = %+v, want fail-4 then fail-7", got)
	}
	if got[1].Route == nil || got[1].Route.Target != "h7.test:443" {
		t.Fatalf("route missing from result: %+v", got[1].Route)
	}
	// 深拷贝：改返回值不能影响总线里的记录，否则 UI 能改到日志本体。
	got[1].Route.Target = "mutated"
	again := bus.TailMatching(1, func(e LogEntry) bool { return e.Source == AccessFail })
	if len(again) != 1 || again[0].Route == nil || again[0].Route.Target != "h7.test:443" {
		t.Fatalf("TailMatching shared a route pointer: %+v", again)
	}
	if bus.TailMatching(0, func(LogEntry) bool { return true }) != nil {
		t.Fatal("limit 0 must return nil")
	}
	if none := bus.TailMatching(3, func(e LogEntry) bool { return e.Source == "absent" }); none != nil {
		t.Fatalf("no match must return nil, got %+v", none)
	}
}
