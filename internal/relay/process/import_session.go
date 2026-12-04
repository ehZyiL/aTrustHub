package process

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/relay"
	"github.com/ehzyil/connect-hub/internal/relay/contract"
	vpncontract "github.com/ehzyil/connect-hub/internal/vpn/contract"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

type importedSession struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	writeMu  sync.Mutex
	infoMu   sync.RWMutex
	info     vpncontract.SessionInfo
	epoch    uint64
	revision string
	point    model.AccessPoint
	save     func(string, contract.RelaySnapshotSource, *workeripc.ResourceSnapshot) error
	data     *remoteSource
	updates  chan vpncontract.SessionUpdate
	events   chan event
	done     chan struct{}
	errMu    sync.RWMutex
	endErr   error
	closed   atomic.Bool
	seq      atomic.Uint64
}

var (
	_ vpncontract.Session        = (*importedSession)(nil)
	_ vpncontract.StrictSession  = (*importedSession)(nil)
	_ vpncontract.SessionWatcher = (*importedSession)(nil)
	_ vpncontract.SessionUpdater = (*importedSession)(nil)
	_ vpncontract.DNSExchanger   = (*importedSession)(nil)
)

// The alias table lives in connect-hub-relay; the Hub only receives the
// rewritten packet and the aliases the platform has to publish.
var _ vpncontract.MappedDNSExchanger = (*importedSession)(nil)

// mappedDNSResponse is the broker representation of one capture DNS exchange.
// DNS is base64 in JSON; the alias batch is bounded by the capture contract.
type mappedDNSResponse struct {
	DNS     []byte               `json:"dns"`
	Aliases []workeripc.DNSAlias `json:"aliases,omitempty"`
}

type importedRelayError struct {
	cause *contract.Error
}

func (err *importedRelayError) Error() string { return err.cause.Message }
func (err *importedRelayError) Unwrap() error { return err.cause }

func importFailureEvent(kind string, err error, fallback string) event {
	if err == nil {
		return event{Kind: kind}
	}
	var failure *contract.Error
	if errors.As(err, &failure) {
		return event{Kind: kind, Error: err.Error(), ErrorCode: failure.Code}
	}
	return event{Kind: kind, Error: fallback}
}

func importEventError(result event) error {
	if result.Error == "" {
		return nil
	}
	if result.ErrorCode != "" {
		return &importedRelayError{cause: &contract.Error{Code: result.ErrorCode, Message: result.Error}}
	}
	return errors.New(result.Error)
}

// NewConnector runs imported LAN relay sessions in connect-hub-relay. A missing
// or mismatched component is a hard error; the Hub never reconnects directly.
func NewConnector(executable string, saveSnapshot func(string, contract.RelaySnapshotSource, *workeripc.ResourceSnapshot) error) vpncontract.Connector {
	return NewConnectorWithLicense(executable, saveSnapshot, nil)
}

func NewConnectorWithLicense(executable string, saveSnapshot func(string, contract.RelaySnapshotSource, *workeripc.ResourceSnapshot) error, source LicenseSource) vpncontract.Connector {
	return func(ctx context.Context, point model.AccessPoint, creds vpncontract.Credentials) (vpncontract.Session, error) {
		if point.Protocol != model.ProtocolLANRelay || point.Relay == nil || (point.Relay.Version != 1 && point.Relay.Version != 2) {
			return nil, errors.New("分享接入点身份无效或版本不受支持")
		}
		if creds.Login == "" {
			if point.Relay.Version == 2 {
				return nil, errors.New("设备凭据缺失，请删除此节点后从发现列表重新配对")
			}
			return nil, errors.New("分享口令缺失，请重新导入")
		}
		if executable == "" {
			return nil, errors.New("缺少局域网分享组件 connect-hub-relay")
		}
		session, err := startImported(ctx, executable, point, creds.Login, saveSnapshot, source)
		if err != nil {
			return nil, err
		}
		return session, nil
	}
}

func startImported(ctx context.Context, executable string, point model.AccessPoint, token string, save func(string, contract.RelaySnapshotSource, *workeripc.ResourceSnapshot) error, source LicenseSource) (*importedSession, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	probe := newCommandContext(probeCtx, executable, "--protocol-version")
	out, err := probe.Output()
	cancel()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || strings.TrimSpace(string(out)) != ProtocolVersion {
		return nil, errors.New("局域网分享组件版本不兼容，请重新安装完整程序")
	}
	cmd := newCommand(executable)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("局域网分享组件无法启动：%w", err)
	}
	input, output, watchLicense, err := authorizeRelayProcess(ctx, source, "import", cmd, stdin, stdout)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	s := &importedSession{cmd: cmd, stdin: input, point: point, save: save,
		updates: make(chan vpncontract.SessionUpdate, 4), events: make(chan event, 4), done: make(chan struct{})}
	ready := make(chan event, 1)
	go s.wait(output, ready)
	start := startup{Version: ProtocolVersion, Mode: "import", Point: point, Token: token}
	if err := json.NewEncoder(stdin).Encode(start); err != nil {
		_ = s.stop()
		return nil, fmt.Errorf("局域网分享组件握手失败：%w", err)
	}
	select {
	case e := <-ready:
		if ctx.Err() != nil {
			_ = s.stop()
			return nil, ctx.Err()
		}
		if e.Kind != "ready" || e.Info == nil || e.Port <= 0 || e.Port > 65535 || e.Token == "" {
			_ = s.stop()
			return nil, errors.New("局域网分享组件返回无效会话")
		}
		if err := s.Err(); err != nil {
			_ = s.stop()
			return nil, err
		}
		s.info = vpncontract.CloneInfo(*e.Info)
		s.epoch, s.revision = e.Epoch, e.Revision
		s.data = newBrokerClient(net.JoinHostPort("127.0.0.1", fmt.Sprint(e.Port)), e.Token)
		if save != nil && point.Relay != nil {
			identity := contract.RelaySnapshotSource{ShareID: point.Relay.ShareID, Fingerprint: point.Relay.CertificateSHA256}
			if err := save(point.ID, identity, s.info.Resources); err != nil {
				_ = s.stop()
				return nil, fmt.Errorf("历史归属无法保存：%w", err)
			}
		}
		go s.consumeEvents()
		watchLicense(s.done)
		return s, nil
	case <-ctx.Done():
		_ = s.stop()
		return nil, ctx.Err()
	case <-s.done:
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err := s.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("分享组件在会话建立前退出")
	case <-time.After(relay.FirstConnectBudget + time.Second):
		_ = s.stop()
		return nil, errors.New("连接分享组件超时")
	}
}

func (s *importedSession) consumeEvents() {
	defer close(s.updates)
	for {
		select {
		case <-s.done:
			return
		case e := <-s.events:
			s.applyEvent(e)
		}
	}
}

const maxImportEvent = contract.MaxSnapshotBytes + (128 << 10)

func (s *importedSession) readEvents(r io.Reader, ready chan<- event) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxImportEvent)
	started := false
	for scanner.Scan() {
		var e event
		if json.Unmarshal(scanner.Bytes(), &e) != nil {
			continue
		}
		switch e.Kind {
		case "ready":
			if !started {
				ready <- e
				started = true
			}
		case "error", "ended":
			s.recordError(importEventError(e))
		case "update":
			select {
			case s.events <- e:
			default:
				select {
				case <-s.events:
				default:
				}
				s.events <- e
			}
		}
	}
	return scanner.Err()
}

func (s *importedSession) wait(stdout io.Reader, ready chan<- event) {
	if err := s.readEvents(stdout, ready); err != nil {
		s.recordError(errors.New("局域网分享组件输出无法读取"))
		_ = s.cmd.Process.Kill()
	}
	if err := s.cmd.Wait(); err != nil {
		s.recordError(fmt.Errorf("局域网分享组件异常退出：%w", err))
	}
	close(s.done)
}

func (s *importedSession) recordError(err error) {
	if err == nil {
		return
	}
	s.errMu.Lock()
	if s.endErr == nil {
		s.endErr = err
	}
	s.errMu.Unlock()
}

func (s *importedSession) applyEvent(e event) {
	if e.Info == nil {
		return
	}
	info := vpncontract.CloneInfo(*e.Info)
	if s.save != nil && s.point.Relay != nil {
		identity := contract.RelaySnapshotSource{ShareID: s.point.Relay.ShareID, Fingerprint: s.point.Relay.CertificateSHA256}
		if err := s.save(s.point.ID, identity, info.Resources); err != nil {
			s.recordError(fmt.Errorf("资源归属无法保存：%w", err))
			_ = s.send(command{Operation: "stop"})
			return
		}
	}
	s.infoMu.Lock()
	s.info, s.epoch, s.revision = info, e.Epoch, e.Revision
	s.infoMu.Unlock()
	seq := s.seq.Add(1)
	update := vpncontract.SessionUpdate{Sequence: seq, Info: vpncontract.CloneInfo(info)}
	select {
	case s.updates <- update:
	default:
		select {
		case <-s.updates:
		default:
		}
		select {
		case s.updates <- update:
		default:
		}
	}
}

func (s *importedSession) Info() vpncontract.SessionInfo {
	s.infoMu.RLock()
	defer s.infoMu.RUnlock()
	return vpncontract.CloneInfo(s.info)
}

func (s *importedSession) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	return s.DialVPN(ctx, network, addr)
}

func (s *importedSession) DialVPN(ctx context.Context, network, addr string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" {
		return nil, vpncontract.ErrStrictVPNUnavailable
	}
	if s.closed.Load() {
		return nil, net.ErrClosed
	}
	s.infoMu.RLock()
	revision := s.revision
	s.infoMu.RUnlock()
	return s.data.DialVPN(ctx, revision, addr)
}

func (s *importedSession) ExchangeDNS(ctx context.Context, query []byte) ([]byte, error) {
	if s.closed.Load() {
		return nil, net.ErrClosed
	}
	s.infoMu.RLock()
	revision := s.revision
	s.infoMu.RUnlock()
	return s.data.ExchangeDNS(ctx, revision, query)
}

func (s *importedSession) ExchangeMappedDNS(ctx context.Context, query []byte, prefix string) (workeripc.Message, error) {
	if s.closed.Load() {
		return workeripc.Message{}, net.ErrClosed
	}
	s.infoMu.RLock()
	revision := s.revision
	s.infoMu.RUnlock()
	return s.data.ExchangeMappedDNS(ctx, revision, query, prefix)
}

func (s *importedSession) Done() <-chan struct{}                     { return s.done }
func (s *importedSession) Updates() <-chan vpncontract.SessionUpdate { return s.updates }

func (s *importedSession) Err() error {
	s.errMu.RLock()
	defer s.errMu.RUnlock()
	return s.endErr
}

func (s *importedSession) Close() error {
	if !s.closed.CompareAndSwap(false, true) {
		return nil
	}
	err := s.send(command{Operation: "stop"})
	select {
	case <-s.done:
	case <-time.After(8 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
	_ = s.stdin.Close()
	return err
}

func (s *importedSession) stop() error {
	_ = s.send(command{Operation: "stop"})
	_ = s.stdin.Close()
	_ = s.cmd.Process.Kill()
	select {
	case <-s.done:
	case <-time.After(3 * time.Second):
	}
	return nil
}

func (s *importedSession) send(c command) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return json.NewEncoder(s.stdin).Encode(c)
}
