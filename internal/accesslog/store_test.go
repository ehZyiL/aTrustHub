package accesslog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

func TestPublicTrafficCannotEvictManagedEvidence(t *testing.T) {
	for outcome, limit := range map[string]int{"failure": MaxFailures, "recovered": MaxRecovered} {
		t.Run(outcome, func(t *testing.T) {
			s := New("run")
			s.Observe(sample(outcome))
			public := sample(outcome)
			public.Managed = false
			for range 2 * limit {
				s.Observe(public)
			}
			p, err := s.Page(PageRequest{ManagedOnly: true})
			if err != nil || len(p.Events) != 1 || p.Events[0].Sequence != 1 || !p.Gap || p.NextCursor != s.sequence || len(s.events) != limit {
				t.Fatal("public flood displaced managed evidence or lost the gap", p, err)
			}
			for range limit {
				s.Observe(sample(outcome))
			}
			before := slices.Clone(s.events)
			s.Observe(public)
			if !reflect.DeepEqual(before, s.events) || s.bytes > MaxCacheBytes {
				t.Fatal("a full managed bucket must drop new public evidence within the same cap")
			}
			p, _ = s.Page(PageRequest{Cursor: s.sequence - 1})
			if !p.Gap || p.EvictedThrough != s.sequence || p.NextCursor != s.sequence || len(p.Events) != 0 {
				t.Fatal("immediate public eviction lost cursor gap", p)
			}
		})
	}
}

func TestRelayErrorsUseCodesWithoutParsingMessages(t *testing.T) {
	for code, want := range map[relaycontract.Code]string{
		relaycontract.CodeDialTimeout: "timeout", relaycontract.CodeResourceDenied: "policy_blocked",
		relaycontract.CodeDNSUnauthorized: "policy_blocked", relaycontract.CodeInvalidCredentials: "policy_blocked",
		relaycontract.CodeStaleResources: "resource_changed", relaycontract.CodeShareClosed: "resource_changed",
		relaycontract.CodeSessionExpired: "resource_changed", relaycontract.CodeVPNUnavailable: "gateway_offline",
		relaycontract.CodeBusy: "flow_limit", relaycontract.CodeProtocolUnsupported: "unsupported",
		relaycontract.CodeTargetUnreachable: "connect_failed", relaycontract.Code("unknown"): "connect_failed",
	} {
		err := fmt.Errorf("wrapped: %w", relaycontract.NewError(code, "timeout refused password=secret"))
		if got := ErrorCode(err); got != want {
			t.Fatalf("%s: got %s want %s", code, got, want)
		}
		s := New("run")
		_, op, _ := Begin(context.Background(), s, "connect", "service_probe", "tcp", "portal.test:443")
		op.AddAttempt("point", 1, "v1", time.Millisecond, err)
		op.Finish(err)
		page, _ := s.Page(PageRequest{})
		encoded, _ := json.Marshal(page)
		if len(page.Events) != 1 || page.Events[0].ErrorCode != want || page.Events[0].Attempts[0].ErrorCode != want || strings.Contains(string(encoded), "secret") {
			t.Fatal("typed error classification leaked or lost its code", page)
		}
	}
}

func sample(outcome string) Event {
	return Event{Kind: "connect", Entry: "tun", Outcome: outcome, Stage: "connect", ErrorCode: "refused", Target: ParseTarget("tcp4", "portal.test:443"), Managed: true}
}

func TestSharedKotlinFixtureMatchesStoreContract(t *testing.T) {
	data, err := os.ReadFile("testdata/business-events-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var expected Page
	if err = json.Unmarshal(data, &expected); err != nil {
		t.Fatal(err)
	}
	s := New(expected.RunID)
	for _, e := range expected.Events {
		s.Observe(e)
	}
	p, err := s.Page(PageRequest{})
	if err != nil || !reflect.DeepEqual(p, expected) {
		t.Fatalf("fixture differs from runtime: %+v %v", p, err)
	}
}

func TestPagingSeparateRetentionGapClearAndIsolation(t *testing.T) {
	s := New("run")
	s.Observe(sample("failure")) // retained old failure must not hide later evictions
	for range MaxRecovered + 3 {
		s.Observe(sample("recovered"))
	}
	p, err := s.Page(PageRequest{Cursor: 1, Limit: 64})
	if err != nil || !p.Gap || p.EvictedThrough != 4 || len(p.Events) != MaxRecovered {
		t.Fatalf("%+v %v", p, err)
	}
	p, _ = s.Page(PageRequest{Outcome: "failure", Cursor: 1})
	if len(p.Events) != 0 || p.HasMore || p.NextCursor != s.sequence {
		t.Fatal("filter failed to advance", p)
	}
	for range MaxFailures + 1 {
		s.Observe(sample("failure"))
	}
	p, _ = s.Page(PageRequest{Limit: 1})
	if !p.HasMore || len(p.Events) != 1 {
		t.Fatal(p)
	}
	p.Events[0].Target.Host = "mutated.test"
	again, _ := s.Page(PageRequest{Limit: 1})
	if again.Events[0].Target.Host != "portal.test" {
		t.Fatal("mutable cache")
	}
	cleared, err := s.Clear(p.RunID, p.ClearEpoch)
	if err != nil || len(cleared.Events) != 0 || cleared.ClearEpoch != p.ClearEpoch+1 {
		t.Fatal(cleared, err)
	}
	reset, _ := s.Page(PageRequest{RunID: p.RunID, ClearEpoch: p.ClearEpoch, Cursor: p.NextCursor})
	if !reset.Reset || reset.Gap {
		t.Fatal(reset)
	}
	if _, err := s.Clear(p.RunID, p.ClearEpoch); err == nil {
		t.Fatal("stale clear accepted")
	}
	reset, _ = New("other").Page(PageRequest{RunID: p.RunID, Cursor: p.NextCursor})
	if !reset.Reset {
		t.Fatal("core restart not detected")
	}
}

func TestOperationAggregatesFailuresAndExcludesCancellationSuccess(t *testing.T) {
	s := New("run")
	ctx := WithMetadata(context.Background(), Metadata{Entry: "tun", NetworkEpoch: 2, TUNEpoch: 4})
	ctx, op, own := Begin(ctx, s, "connect", "proxy", "tcp", "portal.test:443")
	_, nested, nestedOwner := Begin(ctx, s, "connect", "proxy", "tcp", "portal.test:443")
	if !own || nestedOwner || nested != op {
		t.Fatal("nested operation duplicated")
	}
	op.AddAttempt("point-a", 1, "v1", time.Millisecond, syscall.ECONNREFUSED)
	op.AddAttempt("point-b", 2, "v2", time.Millisecond, nil)
	op.Finish(nil)
	op.Finish(errors.New("late"))
	for _, err := range []error{nil, context.Canceled} {
		_, o, _ := Begin(context.Background(), s, "connect", "proxy", "tcp", "a.test:443")
		o.Finish(err)
	}
	p, _ := s.Page(PageRequest{})
	if len(p.Events) != 1 {
		t.Fatal(p)
	}
	e := p.Events[0]
	if e.Outcome != "recovered" || e.ActualPointID != "point-b" || e.AttemptCount != 2 || e.ErrorCode != "" || e.Entry != "tun" || e.NetworkEpoch != 2 || e.TUNEpoch != 4 {
		t.Fatal(e)
	}
}

func TestUserCancellationSuppressesStaleSessionFailure(t *testing.T) {
	s := New("run")
	ctx, cancel := context.WithCancel(context.Background())
	_, op, _ := Begin(ctx, s, "connect", "tun", "tcp", "portal.test:443")
	cancel()
	op.Finish(net.ErrClosed)
	p, _ := s.Page(PageRequest{})
	if len(p.Events) != 0 {
		t.Fatal("user stop appeared as session failure", p)
	}
}

type flowError struct{ result workeripc.FlowResult }

func (e flowError) Error() string                    { return "password=secret" }
func (e flowError) FlowResult() workeripc.FlowResult { return e.result }

func TestErrorClassificationIsTypedAndTargetsRejectURLData(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errors.New("timeout 拒绝 dns password=secret"), "connect_failed"},
		{fmt.Errorf("wrapper: %w", syscall.ECONNREFUSED), "refused"}, {context.DeadlineExceeded, "timeout"}, {context.Canceled, "canceled"}, {net.ErrClosed, "resource_changed"},
		{flowError{workeripc.FlowResult{Target: "a.test:443", Route: "blocked", Failure: "denied"}}, "policy_blocked"},
		{flowError{workeripc.FlowResult{Target: "a.test:443/?token=secret", Route: "blocked", Failure: "denied"}}, "connect_failed"},
	} {
		if got := ErrorCode(tc.err); got != tc.want {
			t.Fatalf("got %s want %s", got, tc.want)
		}
	}
	for _, address := range []string{"https://a.test:443/?token=secret", "a.test/?token=secret:443", "user:secret@a.test:443", "a.test\nsecret:443"} {
		if got := ParseTarget("tcp", address); got.Host != "" {
			t.Fatal(got)
		}
	}
}

func TestBoundedConcurrentPagesAndPrivateFields(t *testing.T) {
	s := New("run")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				e := sample("failure")
				e.RuleID = "password=secret"
				for range 64 {
					e.Attempts = append(e.Attempts, Attempt{PointID: strings.Repeat("p", 64), ResourceVersion: strings.Repeat("v", 64), ErrorCode: "refused", Outcome: "failure"})
					e.PlannedPointIDs = append(e.PlannedPointIDs, strings.Repeat("p", 64))
				}
				s.Observe(e)
				p, err := s.Page(PageRequest{Limit: 64})
				encoded, _ := json.Marshal(p)
				if err != nil || len(encoded) > MaxPageBytes || strings.Contains(string(encoded), "secret") {
					t.Error("unsafe page", err, len(encoded))
				}
				for _, e := range p.Events {
					b, _ := json.Marshal(e)
					if len(b) > MaxEventBytes || len(e.Attempts) > 8 || !e.Omitted || e.AttemptCount != 64 {
						t.Error("unbounded event")
					}
				}
			}
		})
	}
	wg.Wait()
	if len(s.events) != MaxFailures || s.bytes > MaxCacheBytes {
		t.Fatal("cache exceeds limits")
	}
}
