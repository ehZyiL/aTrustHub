package capture

import (
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/workeripc"
)

func TestAliasRetirementBoundaries(t *testing.T) {
	expires := int64(100 * time.Second)
	for _, tc := range []struct {
		name string
		now  int64
		want bool
	}{
		{name: "before expiry", now: expires - 1, want: false},
		{name: "inside grace", now: expires + int64(time.Duration(workeripc.CaptureAliasRetireGraceSeconds)*time.Second) - 1, want: false},
		{name: "after grace", now: expires + int64(time.Duration(workeripc.CaptureAliasRetireGraceSeconds)*time.Second) + 1, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := aliasJournalRetired(expires, tc.now); got != tc.want {
				t.Fatalf("journal retired=%v, want %v", got, tc.want)
			}
		})
	}
}

func TestAliasRouteReuseBoundaries(t *testing.T) {
	expires := int64(100 * time.Second)
	for _, tc := range []struct {
		name string
		now  int64
		want bool
	}{
		{name: "before expiry", now: expires - 1, want: false},
		{name: "inside reuse delay", now: expires + int64(time.Duration(workeripc.CaptureAliasReuseDelaySeconds)*time.Second) - 1, want: false},
		{name: "after reuse delay", now: expires + int64(time.Duration(workeripc.CaptureAliasReuseDelaySeconds)*time.Second) + 1, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := aliasRouteRetired(expires, tc.now); got != tc.want {
				t.Fatalf("route retired=%v, want %v", got, tc.want)
			}
		})
	}
}
