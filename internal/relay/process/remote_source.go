package process

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ehzyil/connect-hub/internal/relay"
	contract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

type remoteSource struct {
	address   string
	token     string
	client    *http.Client
	changes   chan struct{}
	done      chan struct{}
	watchDone chan struct{}
	ctx       context.Context
	cancel    context.CancelFunc
	once      sync.Once
	mu        sync.Mutex
	last      contract.SourceSnapshot
}

func newRemoteSource(address, token string) *remoteSource {
	ctx, cancel := context.WithCancel(context.Background())
	base := &remoteSource{address: address, token: token, changes: make(chan struct{}, 1), done: make(chan struct{}), watchDone: make(chan struct{}), ctx: ctx, cancel: cancel,
		client: &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}}
	go base.watch()
	return base
}

func newBrokerClient(address, token string) *remoteSource {
	return &remoteSource{address: address, token: token,
		client: &http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}}
}

func (s *remoteSource) endpoint(path string) string { return "http://" + s.address + path }

func (s *remoteSource) request(ctx context.Context, method, path string, body io.Reader, revision string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.endpoint(path), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	if revision != "" {
		req.Header.Set("X-Resource-Revision", revision)
	}
	return s.client.Do(req)
}

func (s *remoteSource) Snapshot(ctx context.Context) (contract.SourceSnapshot, error) {
	resp, err := s.request(ctx, http.MethodGet, "/snapshot", nil, "")
	if err != nil {
		return contract.SourceSnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return contract.SourceSnapshot{}, fmt.Errorf("source broker returned %s", resp.Status)
	}
	var snap contract.SourceSnapshot
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxBrokerMessage+1))
	if err := dec.Decode(&snap); err != nil {
		return contract.SourceSnapshot{}, err
	}
	if err := snap.Validate(); err != nil {
		return contract.SourceSnapshot{}, err
	}
	return snap, nil
}

func (s *remoteSource) DialVPN(ctx context.Context, revision, target string) (net.Conn, error) {
	if revision == "" || target == "" {
		return nil, errors.New("strict dial requires a resource revision and target")
	}
	addr, err := net.ResolveTCPAddr("tcp4", s.address)
	if err != nil {
		return nil, err
	}
	conn, err := (&net.Dialer{Timeout: relay.DialTimeout}).DialContext(ctx, "tcp4", addr.String())
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	request := "CONNECT /dial HTTP/1.1\r\nHost: " + s.address + "\r\nAuthorization: Bearer " + s.token + "\r\nX-Resource-Revision: " + revision + "\r\nX-Relay-Target: " + target + "\r\n\r\n"
	if _, err := io.WriteString(conn, request); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReaderSize(conn, 4096)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("strict dial refused: %s", resp.Status)
	}
	if err := ctx.Err(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	if br.Buffered() > 0 {
		return &prefixConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

func (s *remoteSource) ExchangeDNS(ctx context.Context, revision string, query []byte) ([]byte, error) {
	if len(query) == 0 || len(query) > relay.MaxDNSBody {
		return nil, errors.New("DNS query exceeds limit")
	}
	resp, err := s.request(ctx, http.MethodPost, "/dns", strings.NewReader(string(query)), revision)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DNS broker returned %s", resp.Status)
	}
	answer, err := io.ReadAll(io.LimitReader(resp.Body, int64(relay.MaxDNSBody)+1))
	if err != nil || len(answer) > relay.MaxDNSBody {
		return nil, errors.New("DNS response exceeds limit")
	}
	return answer, nil
}

// ExchangeMappedDNS asks the relay child for a capture-rewritten answer. The
// child owns the synthetic alias table, so the same process that later accepts
// a dial to that alias can restore the declared domain before contacting the
// share.
func (s *remoteSource) ExchangeMappedDNS(ctx context.Context, revision string, query []byte, prefix string) (workeripc.Message, error) {
	if len(query) == 0 || len(query) > relay.MaxDNSBody || prefix == "" {
		return workeripc.Message{}, errors.New("mapped DNS query invalid")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint("/dns/mapped"), strings.NewReader(string(query)))
	if err != nil {
		return workeripc.Message{}, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("X-Resource-Revision", revision)
	req.Header.Set("X-Capture-Prefix", prefix)
	resp, err := s.client.Do(req)
	if err != nil {
		return workeripc.Message{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return workeripc.Message{}, fmt.Errorf("mapped DNS broker returned %s", resp.Status)
	}
	var out mappedDNSResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, int64(relay.MaxDNSBody)+(64<<10))).Decode(&out); err != nil {
		return workeripc.Message{}, errors.New("mapped DNS response invalid")
	}
	if len(out.DNS) == 0 || len(out.DNS) > relay.MaxDNSBody || len(out.Aliases) > workeripc.MaxCaptureAliases {
		return workeripc.Message{}, errors.New("mapped DNS response exceeds limit")
	}
	return workeripc.Message{DNS: out.DNS, DNSAliases: out.Aliases}, nil
}

func (s *remoteSource) Changes() <-chan struct{} { return s.changes }
func (s *remoteSource) Done() <-chan struct{}    { return s.done }
func (s *remoteSource) Close() error {
	s.once.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		if s.done != nil {
			close(s.done)
		}
	})
	s.client.CloseIdleConnections()
	if s.watchDone != nil {
		<-s.watchDone
	}
	return nil
}

func (s *remoteSource) watch() {
	defer close(s.watchDone)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	healthTicker := time.NewTicker(time.Second)
	defer healthTicker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
			snap, err := s.Snapshot(ctx)
			cancel()
			if err == nil {
				s.mu.Lock()
				changed := s.last.Revision != "" && (s.last.Epoch != snap.Epoch || s.last.Revision != snap.Revision)
				s.last = snap
				s.mu.Unlock()
				if changed {
					select {
					case s.changes <- struct{}{}:
					default:
					}
				}
			}
		case <-healthTicker.C:
			ctx, cancel := context.WithTimeout(s.ctx, time.Second)
			resp, err := s.request(ctx, http.MethodGet, "/health", nil, "")
			cancel()
			if err != nil {
				s.once.Do(func() { close(s.done) })
				return
			}
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusGone {
				s.once.Do(func() { close(s.done) })
				return
			}
		}
	}
}
