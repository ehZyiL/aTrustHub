package wincapture

import (
	"testing"
	"time"
)

func TestStopRetryBackoffGrowsAndCaps(t *testing.T) {
	want := []time.Duration{
		250 * time.Millisecond,
		500 * time.Millisecond,
		1 * time.Second,
		2 * time.Second,
		2 * time.Second,
		2 * time.Second,
	}
	for i, expected := range want {
		if got := stopRetryBackoff(i + 1); got != expected {
			t.Fatalf("attempt %d = %s, want %s", i+1, got, expected)
		}
	}
	if got := stopRetryBackoff(0); got != 250*time.Millisecond {
		t.Fatalf("attempt 0 = %s", got)
	}
}
