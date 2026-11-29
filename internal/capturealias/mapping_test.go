package capturealias

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/workeripc"
	"github.com/miekg/dns"
)

const testPrefix = "198.19.64.0/20"

func mustMapping(t *testing.T) *Mapping {
	t.Helper()
	m, err := New(testPrefix)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func allowAll(_ string, ip netip.Addr) (string, bool) {
	return ip.String(), true
}

func answerFor(t *testing.T, name string, ttl uint32, records ...string) (*dns.Msg, *dns.Msg) {
	t.Helper()
	query := new(dns.Msg).SetQuestion(name, dns.TypeA)
	answer := new(dns.Msg).SetReply(query)
	for _, record := range records {
		rr, err := dns.NewRR(record)
		if err != nil {
			t.Fatal(err)
		}
		if a, ok := rr.(*dns.A); ok && ttl > 0 {
			a.Hdr.Ttl = ttl
		}
		answer.Answer = append(answer.Answer, rr)
	}
	return query, answer
}

func TestRejectsInvalidPrefix(t *testing.T) {
	for _, prefix := range []string{"", "198.19.64.0/19", "198.18.64.0/20", "10.0.0.0/20", "198.19.64.1/20"} {
		if _, err := New(prefix); err == nil {
			t.Fatalf("accepted invalid prefix %q", prefix)
		}
	}
}

func TestRewriteAllocatesStableAliases(t *testing.T) {
	m := mustMapping(t)
	query, answer := answerFor(t, "app.corp.test.", 30, "app.corp.test. 30 IN A 10.5.1.7", "app.corp.test. 30 IN A 10.5.1.8")
	first, aliases, err := m.Rewrite(query, answer, func(domain string, ip netip.Addr) (string, bool) {
		if domain != "app.corp.test" {
			t.Fatalf("unexpected domain %q", domain)
		}
		return "app.corp.test", true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(aliases) != 2 || aliases[0].Original != "10.5.1.7" || aliases[1].Original != "10.5.1.8" {
		t.Fatalf("unexpected aliases: %+v", aliases)
	}
	if aliases[0].TTL != 30 {
		t.Fatalf("alias TTL = %d, want 30", aliases[0].TTL)
	}
	for _, a := range aliases {
		addr := netip.MustParseAddr(a.Address)
		if !strings.HasPrefix(addr.String(), "198.19.64.") {
			t.Fatalf("alias outside prefix: %s", addr)
		}
		target, err := m.Lookup(addr)
		if err != nil {
			t.Fatalf("lookup %s: %v", addr, err)
		}
		if target.Name != "app.corp.test" {
			t.Fatalf("dial name = %q, want the declared domain", target.Name)
		}
	}
	if got := first.Answer[0].(*dns.A).A.String(); got != aliases[0].Address {
		t.Fatalf("answer address = %s, want %s", got, aliases[0].Address)
	}

	// Re-answering the same pair must not allocate a second alias.
	_, again, err := m.Rewrite(query, answer, func(string, netip.Addr) (string, bool) { return "app.corp.test", true })
	if err != nil {
		t.Fatal(err)
	}
	if again[0].Address != aliases[0].Address || again[1].Address != aliases[1].Address {
		t.Fatalf("aliases changed between identical answers: %+v then %+v", aliases, again)
	}
}

func TestChangedDNSAnswerDoesNotRetargetOldAlias(t *testing.T) {
	m := mustMapping(t)
	query, firstAnswer := answerFor(t, "app.corp.test.", 30, "app.corp.test. 30 IN A 10.5.1.7")
	_, first, err := m.Rewrite(query, firstAnswer, func(string, netip.Addr) (string, bool) { return "app.corp.test", true })
	if err != nil {
		t.Fatal(err)
	}
	_, secondAnswer := answerFor(t, "app.corp.test.", 30, "app.corp.test. 30 IN A 10.5.1.8")
	_, second, err := m.Rewrite(query, secondAnswer, func(string, netip.Addr) (string, bool) { return "app.corp.test", true })
	if err != nil {
		t.Fatal(err)
	}
	old, err := m.Lookup(netip.MustParseAddr(first[0].Address))
	if err != nil || old.Original.String() != "10.5.1.7" {
		t.Fatalf("old alias target changed: target=%+v err=%v", old, err)
	}
	if first[0].Address == second[0].Address {
		t.Fatal("changed DNS answer reused the old alias")
	}
}

func TestInvalidateExpiresAliasesWithoutReusingAddresses(t *testing.T) {
	m := mustMapping(t)
	query, answer := answerFor(t, "app.corp.test.", 30, "app.corp.test. 30 IN A 10.5.1.7")
	_, first, err := m.Rewrite(query, answer, func(string, netip.Addr) (string, bool) { return "app.corp.test", true })
	if err != nil {
		t.Fatal(err)
	}
	m.Invalidate()
	if _, err := m.Lookup(netip.MustParseAddr(first[0].Address)); !errors.Is(err, ErrAliasExpired) {
		t.Fatalf("invalidated alias lookup error = %v", err)
	}
	_, second, err := m.Rewrite(query, answer, func(string, netip.Addr) (string, bool) { return "app.corp.test", true })
	if err != nil {
		t.Fatal(err)
	}
	if first[0].Address == second[0].Address {
		t.Fatal("invalidated alias address was reused")
	}
}

func TestExpiredAliasIsRecycledAfterPlatformGrace(t *testing.T) {
	now := time.Unix(1000, 0)
	m, err := newMapping(testPrefix, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.allocate("first.corp.test", netip.MustParseAddr("10.5.1.7"), "first.corp.test", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < int(m.last-m.first+1); i++ {
		if _, err := m.allocate(fmt.Sprintf("host-%d.corp.test", i), netip.MustParseAddr("10.5.1.7"), "10.5.1.7", time.Second); err != nil {
			t.Fatalf("fill alias pool at %d: %v", i, err)
		}
	}
	now = now.Add(time.Duration(workeripc.CaptureAliasReuseDelaySeconds) * time.Second)
	if _, err := m.allocate("blocked.corp.test", netip.MustParseAddr("10.5.1.8"), "10.5.1.8", time.Second); err == nil {
		t.Fatal("pool unexpectedly allocated before the retirement boundary")
	}
	now = now.Add(2 * time.Second)
	recycled, err := m.allocate("recycled.corp.test", netip.MustParseAddr("10.5.1.8"), "10.5.1.8", time.Second)
	if err != nil {
		t.Fatalf("expired aliases did not free a slot: %v", err)
	}
	if recycled != first {
		t.Fatalf("allocator did not recycle the oldest slot: first=%s recycled=%s", first, recycled)
	}
}

func TestInvalidatedAliasRecyclesOnlyAfterMaximumCacheLifetime(t *testing.T) {
	now := time.Unix(1000, 0)
	m, err := newMapping(testPrefix, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.allocate("first.corp.test", netip.MustParseAddr("10.5.1.7"), "first.corp.test", 60*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < int(m.last-m.first+1); i++ {
		if _, err := m.allocate(fmt.Sprintf("host-%d.corp.test", i), netip.MustParseAddr("10.5.1.7"), "10.5.1.7", 60*time.Second); err != nil {
			t.Fatalf("fill alias pool at %d: %v", i, err)
		}
	}
	m.Invalidate()
	now = now.Add(invalidationHold - time.Second)
	if _, err := m.allocate("blocked.corp.test", netip.MustParseAddr("10.5.1.8"), "10.5.1.8", time.Second); err == nil {
		t.Fatal("invalidated address was reused while a cached answer could remain")
	}
	now = now.Add(2 * time.Second)
	recycled, err := m.allocate("recycled.corp.test", netip.MustParseAddr("10.5.1.8"), "10.5.1.8", time.Second)
	if err != nil {
		t.Fatalf("invalidated aliases did not free a slot: %v", err)
	}
	if recycled != first {
		t.Fatalf("allocator did not recycle the oldest invalidated slot: first=%s recycled=%s", first, recycled)
	}
}

func TestRewriteUsesAddressWhenOnlyAnIPRuleMatches(t *testing.T) {
	m := mustMapping(t)
	query, answer := answerFor(t, "svc.corp.test.", 60, "svc.corp.test. 60 IN A 10.6.0.9")
	_, aliases, err := m.Rewrite(query, answer, func(_ string, ip netip.Addr) (string, bool) {
		return ip.String(), true
	})
	if err != nil {
		t.Fatal(err)
	}
	target, err := m.Lookup(netip.MustParseAddr(aliases[0].Address))
	if err != nil {
		t.Fatal(err)
	}
	if target.Name != "10.6.0.9" {
		t.Fatalf("dial name = %q, want the original address", target.Name)
	}
}

func TestRewriteRefusesUnauthorizedAnswer(t *testing.T) {
	m := mustMapping(t)
	query, answer := answerFor(t, "evil.corp.test.", 60, "evil.corp.test. 60 IN A 203.0.113.9")
	out, aliases, err := m.Rewrite(query, answer, func(string, netip.Addr) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if len(aliases) != 0 || out.Rcode != dns.RcodeServerFailure {
		t.Fatalf("unauthorized answer was not refused: rcode=%d aliases=%+v", out.Rcode, aliases)
	}
}

func TestRewriteFlattensCNAMEChain(t *testing.T) {
	m := mustMapping(t)
	query := new(dns.Msg).SetQuestion("portal.corp.test.", dns.TypeA)
	answer := new(dns.Msg).SetReply(query)
	for _, record := range []string{
		"portal.corp.test. 60 IN CNAME edge.corp.test.",
		"edge.corp.test. 30 IN A 10.7.0.4",
	} {
		rr, err := dns.NewRR(record)
		if err != nil {
			t.Fatal(err)
		}
		answer.Answer = append(answer.Answer, rr)
	}
	out, aliases, err := m.Rewrite(query, answer, func(domain string, _ netip.Addr) (string, bool) {
		return domain, domain == "portal.corp.test"
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(aliases) != 1 {
		t.Fatalf("aliases = %+v", aliases)
	}
	if got := out.Answer[0].Header().Name; got != "portal.corp.test." {
		t.Fatalf("answer owner = %q, want the queried name", got)
	}
	if out.Answer[0].Header().Ttl != 30 {
		t.Fatalf("ttl = %d, want the shortest chain ttl", out.Answer[0].Header().Ttl)
	}
}

func TestAliasExpiryAndUnknownAddress(t *testing.T) {
	now := time.Unix(1000, 0)
	m, err := newMapping(testPrefix, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	query, answer := answerFor(t, "app.corp.test.", 1, "app.corp.test. 1 IN A 10.5.1.7")
	_, aliases, err := m.Rewrite(query, answer, func(string, netip.Addr) (string, bool) { return "app.corp.test", true })
	if err != nil {
		t.Fatal(err)
	}
	alias := netip.MustParseAddr(aliases[0].Address)
	if _, err := m.Lookup(alias); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if _, err := m.Lookup(alias); !errors.Is(err, ErrAliasExpired) {
		t.Fatalf("expired alias lookup error = %v", err)
	}
	if _, err := m.Lookup(netip.MustParseAddr("198.19.65.1")); !errors.Is(err, ErrNoAlias) {
		t.Fatalf("unknown alias lookup error = %v", err)
	}
}

func TestParseAndVerifyAnswer(t *testing.T) {
	query := new(dns.Msg).SetQuestion("app.corp.test.", dns.TypeA)
	packet, err := query.Pack()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseQuery(packet)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyAnswer(parsed, new(dns.Msg).SetReply(parsed)); err != nil {
		t.Fatal(err)
	}
	other := new(dns.Msg).SetQuestion("other.corp.test.", dns.TypeA)
	if err := VerifyAnswer(parsed, new(dns.Msg).SetReply(other)); err == nil {
		t.Fatal("a response for another name was accepted")
	}
	if _, err := ParseQuery([]byte("short")); err == nil {
		t.Fatal("a truncated query was accepted")
	}
	oversized := make([]byte, workeripc.MaxDNSMessage+1)
	if _, err := ParseQuery(oversized); err == nil {
		t.Fatal("an oversized query was accepted")
	}
}

func TestRewriteDoesNotLeakIPv6OrAddressHints(t *testing.T) {
	m := mustMapping(t)
	for _, tc := range []struct {
		qtype   uint16
		rcode   int
		answers int
	}{
		{dns.TypeAAAA, dns.RcodeSuccess, 0},
		{dns.TypeHTTPS, dns.RcodeSuccess, 0},
		{dns.TypeSVCB, dns.RcodeSuccess, 0},
		{dns.TypeANY, dns.RcodeRefused, 0},
	} {
		query := new(dns.Msg).SetQuestion("app.corp.test.", tc.qtype)
		answer := new(dns.Msg).SetReply(query)
		rr, err := dns.NewRR("app.corp.test. 60 IN AAAA 2001:db8::1")
		if err != nil {
			t.Fatal(err)
		}
		answer.Answer = []dns.RR{rr}
		out, aliases, err := m.Rewrite(query, answer, allowAll)
		if err != nil {
			t.Fatal(err)
		}
		if len(aliases) != 0 || out.Rcode != tc.rcode || len(out.Answer) != tc.answers {
			t.Fatalf("qtype %d: rcode=%d answer=%v aliases=%+v", tc.qtype, out.Rcode, out.Answer, aliases)
		}
	}
	// An A answer that carries an address hint in Extra must not leak it.
	query, answer := answerFor(t, "app.corp.test.", 30, "app.corp.test. 30 IN A 10.5.1.7")
	hint, err := dns.NewRR("app.corp.test. 30 IN HTTPS 1 . alpn=h2 ipv4hint=10.5.1.7")
	if err != nil {
		t.Fatal(err)
	}
	answer.Extra = append(answer.Extra, hint)
	out, _, err := m.Rewrite(query, answer, allowAll)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Extra) != 0 {
		t.Fatalf("address hint survived the rewrite: %v", out.Extra)
	}
}

func TestRewriteStripsAddressRecordsFromFailureAnswers(t *testing.T) {
	m := mustMapping(t)
	query, answer := answerFor(t, "app.corp.test.", 30, "app.corp.test. 30 IN A 10.5.1.7")
	answer.Rcode = dns.RcodeNameError
	out, aliases, err := m.Rewrite(query, answer, allowAll)
	if err != nil {
		t.Fatal(err)
	}
	if len(aliases) != 0 || out.Rcode != dns.RcodeNameError {
		t.Fatalf("failure answer changed shape: rcode=%d aliases=%+v", out.Rcode, aliases)
	}
	for _, section := range [][]dns.RR{out.Answer, out.Ns, out.Extra} {
		for _, rr := range section {
			if rr.Header().Rrtype == dns.TypeA || rr.Header().Rrtype == dns.TypeAAAA {
				t.Fatalf("failure answer leaked %s", rr)
			}
		}
	}
}

// TestCaptureAliasCaps pins the contract shared with the worker
// implementation: one answer may publish at most workeripc.MaxCaptureAliases
// aliases and no alias may outlive workeripc.MaxCaptureAliasTTL.
func TestCaptureAliasCaps(t *testing.T) {
	m := mustMapping(t)
	query := new(dns.Msg).SetQuestion("app.corp.test.", dns.TypeA)
	long := new(dns.Msg).SetReply(query)
	rr, err := dns.NewRR("app.corp.test. 3600 IN A 10.5.1.7")
	if err != nil {
		t.Fatal(err)
	}
	long.Answer = []dns.RR{rr}
	out, aliases, err := m.Rewrite(query, long, func(string, netip.Addr) (string, bool) { return "app.corp.test", true })
	if err != nil {
		t.Fatal(err)
	}
	if aliases[0].TTL != workeripc.MaxCaptureAliasTTL || out.Answer[0].Header().Ttl != workeripc.MaxCaptureAliasTTL {
		t.Fatalf("TTL was not capped: alias=%d answer=%d", aliases[0].TTL, out.Answer[0].Header().Ttl)
	}

	tooMany := new(dns.Msg).SetReply(query)
	for i := 0; i <= workeripc.MaxCaptureAliases; i++ {
		record, err := dns.NewRR(fmt.Sprintf("app.corp.test. 60 IN A 10.5.%d.%d", i/250, i%250+1))
		if err != nil {
			t.Fatal(err)
		}
		tooMany.Answer = append(tooMany.Answer, record)
	}
	if out, aliases, err := m.Rewrite(query, tooMany, allowAll); err != nil || len(aliases) != 0 || out.Rcode != dns.RcodeServerFailure {
		t.Fatalf("oversized answer was not refused: rcode=%d aliases=%d err=%v", out.Rcode, len(aliases), err)
	}
}

// TestCaptureAliasZeroTTL pins the contract rule: a zero-TTL answer may still
// serve the immediate connection, but the alias must advertise at least one
// second so the platform can install it.
func TestCaptureAliasZeroTTL(t *testing.T) {
	m := mustMapping(t)
	query, answer := answerFor(t, "app.corp.test.", 0, "app.corp.test. 0 IN A 10.5.1.7")
	out, aliases, err := m.Rewrite(query, answer, allowAll)
	if err != nil {
		t.Fatal(err)
	}
	if aliases[0].TTL != 1 || out.Answer[0].Header().Ttl != 0 {
		t.Fatalf("zero TTL mapping = alias %d / answer %d", aliases[0].TTL, out.Answer[0].Header().Ttl)
	}
}
