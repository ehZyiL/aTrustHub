package vpn

import (
	"bytes"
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
