package androidcore

import (
	"errors"
	"testing"

	"github.com/ehzyil/connect-hub/internal/coreipc"
)

const testRunID = "run-1"

func candidate(handle int64, iface, ipv4 string, prefix int) ShareCandidate {
	return ShareCandidate{Handle: handle, Interface: iface, IPv4: ipv4, Prefix: prefix}
}

func TestShareNetworkAcceptsPrivateCandidates(t *testing.T) {
	var changes int
	n := NewShareNetwork(testRunID, func() { changes++ })
	changed, err := n.Update(ShareCandidateSnapshot{RunID: testRunID, Generation: 1, Candidates: []ShareCandidate{
		candidate(7, "wlan0", "192.168.1.24", 24),
		candidate(9, "wlan1", "10.1.2.3", 16),
	}})
	if err != nil || !changed || changes != 1 {
		t.Fatalf("changed=%v changes=%d err=%v", changed, changes, err)
	}
	list := n.LANCandidates()
	if len(list) != 2 || list[0].Name != "wlan0" || list[0].IPv4 != "192.168.1.24" {
		t.Fatalf("candidates = %+v", list)
	}
	if n.Generation() != 1 || n.Identity() == "" {
		t.Fatalf("generation = %d identity = %q", n.Generation(), n.Identity())
	}
	if !n.Has("192.168.1.24") || n.Has("192.168.9.9") {
		t.Fatal("Has did not follow the snapshot")
	}
	iface, ok := n.Interface("wlan1")
	if !ok || iface.Subnet != "10.1.0.0/16" {
		t.Fatalf("interface = %+v ok=%v", iface, ok)
	}
	// The provider hands out copies.
	list[0].IPv4 = "192.168.9.9"
	if n.LANCandidates()[0].IPv4 != "192.168.1.24" {
		t.Fatal("LANCandidates exposed its backing array")
	}
}

func TestShareNetworkRejectsNonLANCandidates(t *testing.T) {
	for name, cand := range map[string]ShareCandidate{
		"public":          candidate(1, "wlan0", "8.8.8.8", 24),
		"loopback":        candidate(1, "lo", "127.0.0.1", 8),
		"nil":             candidate(1, "wlan0", "0.0.0.0", 8),
		"multicast":       candidate(1, "wlan0", "224.0.0.1", 24),
		"ipv6":            candidate(1, "wlan0", "fe80::1", 64),
		"network address": candidate(1, "wlan0", "192.168.1.0", 24),
		"broadcast":       candidate(1, "wlan0", "192.168.1.255", 24),
		"bad prefix":      candidate(1, "wlan0", "192.168.1.4", 33),
		"zero prefix":     candidate(1, "wlan0", "192.168.1.4", 0),
		"bad handle":      candidate(0, "wlan0", "192.168.1.4", 24),
		"empty iface":     candidate(1, "", "192.168.1.4", 24),
		"long iface":      candidate(1, "0123456789012345678901234567890123", "192.168.1.4", 24),
		"space in iface":  candidate(1, "wlan 0", "192.168.1.4", 24),
	} {
		n := NewShareNetwork(testRunID, nil)
		if _, err := n.Update(ShareCandidateSnapshot{RunID: testRunID, Generation: 1, Candidates: []ShareCandidate{cand}}); !errors.Is(err, ErrShareCandidatesInvalid) {
			t.Fatalf("%s: err = %v", name, err)
		}
		if n.Generation() != 0 || len(n.LANCandidates()) != 0 {
			t.Fatalf("%s: an invalid snapshot changed the state", name)
		}
	}
}

func TestShareNetworkRejectsStaleAndReplayedSnapshots(t *testing.T) {
	n := NewShareNetwork(testRunID, nil)
	valid := ShareCandidateSnapshot{RunID: testRunID, Generation: 2, Candidates: []ShareCandidate{candidate(1, "wlan0", "192.168.1.4", 24)}}
	if _, err := n.Update(valid); err != nil {
		t.Fatal(err)
	}
	// An empty list is meaningful and accepted.
	if changed, err := n.Update(ShareCandidateSnapshot{RunID: testRunID, Generation: 3}); err != nil || !changed {
		t.Fatalf("empty snapshot: changed=%v err=%v", changed, err)
	}
	if len(n.LANCandidates()) != 0 {
		t.Fatal("empty snapshot did not clear the candidates")
	}
	for name, snapshot := range map[string]ShareCandidateSnapshot{
		"old generation": {RunID: testRunID, Generation: 2, Candidates: []ShareCandidate{candidate(1, "wlan0", "192.168.1.4", 24)}},
		"duplicate gen":  {RunID: testRunID, Generation: 3, Candidates: []ShareCandidate{candidate(1, "wlan0", "192.168.1.4", 24)}},
		"foreign run":    {RunID: "run-2", Generation: 9, Candidates: []ShareCandidate{candidate(1, "wlan0", "192.168.1.4", 24)}},
		"missing run":    {Generation: 9, Candidates: []ShareCandidate{candidate(1, "wlan0", "192.168.1.4", 24)}},
	} {
		if _, err := n.Update(snapshot); !errors.Is(err, coreipc.ErrStale) {
			t.Fatalf("%s: err = %v", name, err)
		}
		if n.Generation() != 3 {
			t.Fatalf("%s: generation moved to %d", name, n.Generation())
		}
	}
	if _, err := n.Update(ShareCandidateSnapshot{RunID: testRunID}); !errors.Is(err, ErrShareCandidatesInvalid) {
		t.Fatalf("generation 0: err = %v", err)
	}
	// Replaying the exact snapshot is a no-op, not an error.
	same := ShareCandidateSnapshot{RunID: testRunID, Generation: 3}
	if changed, err := n.Update(same); err != nil || changed {
		t.Fatalf("replay: changed=%v err=%v", changed, err)
	}
}

func TestShareNetworkRejectsDuplicatesAndOverflow(t *testing.T) {
	n := NewShareNetwork(testRunID, nil)
	duplicate := ShareCandidateSnapshot{RunID: testRunID, Generation: 1, Candidates: []ShareCandidate{
		candidate(1, "wlan0", "192.168.1.4", 24),
		candidate(2, "wlan0", "192.168.1.5", 24),
	}}
	if _, err := n.Update(duplicate); !errors.Is(err, ErrShareCandidatesInvalid) {
		t.Fatalf("duplicate interface: %v", err)
	}
	duplicate = ShareCandidateSnapshot{RunID: testRunID, Generation: 1, Candidates: []ShareCandidate{
		candidate(1, "wlan0", "192.168.1.4", 24),
		candidate(2, "wlan1", "192.168.1.4", 24),
	}}
	if _, err := n.Update(duplicate); !errors.Is(err, ErrShareCandidatesInvalid) {
		t.Fatalf("duplicate address: %v", err)
	}
	var many []ShareCandidate
	for index := 0; index < maxShareCandidates+1; index++ {
		many = append(many, candidate(int64(index+1), "wlan"+string(rune('a'+index)), "192.168.1."+string(rune('2'+index)), 24))
	}
	if _, err := n.Update(ShareCandidateSnapshot{RunID: testRunID, Generation: 1, Candidates: many}); !errors.Is(err, ErrShareCandidatesInvalid) {
		t.Fatalf("overflow: %v", err)
	}
}

func TestShareNetworkGenerationChangeFiresOnce(t *testing.T) {
	var changes int
	n := NewShareNetwork(testRunID, func() { changes++ })
	if _, err := n.Update(ShareCandidateSnapshot{RunID: testRunID, Generation: 1, Candidates: []ShareCandidate{candidate(1, "wlan0", "192.168.1.4", 24)}}); err != nil {
		t.Fatal(err)
	}
	// Same link, new generation: the callback fires because a new generation
	// invalidates the running instance even when the address is unchanged.
	if _, err := n.Update(ShareCandidateSnapshot{RunID: testRunID, Generation: 2, Candidates: []ShareCandidate{candidate(1, "wlan0", "192.168.1.4", 24)}}); err != nil {
		t.Fatal(err)
	}
	if changes != 2 {
		t.Fatalf("changes = %d", changes)
	}
}
