package androidcore

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/ehzyil/connect-hub/internal/lanname"
	relay "github.com/ehzyil/connect-hub/internal/relay"
	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/relay/discovery"
)

const (
	// maxDiscoveredCandidates bounds what the host renders. The discovery cache
	// already bounds itself; this is the IPC/snapshot budget.
	maxDiscoveredCandidates = 16
	// maxRelayPairPIN stays exactly the invitation length.
	maxRelayPairPIN = relaycontract.InviteDigits
)

// RelayCandidate is one colleague's share as seen on the LAN. It is unverified:
// joining needs the invitation code (v2 pairing) or a pasted v1 code.
type RelayCandidate struct {
	Name            string `json:"name"`
	Instance        string `json:"instance"`
	Address         string `json:"address"`
	Port            int    `json:"port"`
	Interface       string `json:"interface"`
	Pairing         bool   `json:"pairing"`
	ShareID         string `json:"shareId"`
	ProtocolVersion int    `json:"protocolVersion"`
}

// RelayDiscoveryView is what the receiver list shows.
type RelayDiscoveryView struct {
	Browsing   bool             `json:"browsing"`
	Candidates []RelayCandidate `json:"candidates"`
	Error      string           `json:"error,omitempty"`
}

// RelayDiscovery owns the browsing session of the receiver. It only runs while
// the host asks for it: no socket, timer or callback survives the page.
type RelayDiscovery struct {
	interfaces func() []discovery.Interface
	localShare func() string
	known      func() map[string]bool
	backend    discovery.Backend
	logf       func(string, ...any)

	mu       sync.Mutex
	browser  *discovery.Browser
	snapshot discovery.Snapshot
	view     RelayDiscoveryView
	closed   bool
	// epoch changes on every Start and Stop. A start that finishes after the
	// page closed (or after a newer start) must not register its browser.
	epoch uint64
}

// NewRelayDiscovery binds browsing to the host-reported LAN interfaces. The
// core never enumerates interfaces itself: Android app sandboxes may refuse
// netlink route sockets, and the host already knows the candidates.
func NewRelayDiscovery(interfaces func() []discovery.Interface, localShare func() string, backend discovery.Backend, logf func(string, ...any)) *RelayDiscovery {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if localShare == nil {
		localShare = func() string { return "" }
	}
	return &RelayDiscovery{interfaces: interfaces, localShare: localShare, backend: backend, logf: logf}
}

// SetKnownShares installs the "already added" filter. It is separate from the
// constructor so a test can supply a fixed set.
func (d *RelayDiscovery) SetKnownShares(known func() map[string]bool) {
	d.mu.Lock()
	d.known = known
	d.mu.Unlock()
}

// Start opens one browsing generation on the current LAN interfaces.
func (d *RelayDiscovery) Start() error {
	interfaces := d.interfaces()
	if len(interfaces) == 0 {
		return errors.New("没有可用的局域网地址，无法搜索同事的分享")
	}
	if len(interfaces) > maxShareCandidates {
		interfaces = interfaces[:maxShareCandidates]
	}
	for _, iface := range interfaces {
		if !iface.Valid() {
			return errors.New("局域网网卡信息不可用")
		}
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return errors.New("分享已退出")
	}
	d.epoch++
	epoch := d.epoch
	previous := d.browser
	d.browser = nil
	d.snapshot = discovery.Snapshot{}
	d.view = RelayDiscoveryView{Browsing: true, Candidates: []RelayCandidate{}}
	d.mu.Unlock()
	if previous != nil {
		_ = previous.Close()
	}
	browser := discovery.NewBrowser(discovery.BrowserOptions{
		Backend: d.backend,
		Logf:    func(format string, args ...any) { d.logf("[局域网发现] "+format, args...) },
		Emit: func(snapshot discovery.Snapshot) {
			d.mu.Lock()
			d.snapshot = snapshot
			d.mu.Unlock()
		},
	})
	if err := browser.Start(interfaces); err != nil {
		_ = browser.Close()
		d.mu.Lock()
		d.view = RelayDiscoveryView{Browsing: false, Candidates: []RelayCandidate{}, Error: err.Error()}
		d.mu.Unlock()
		return err
	}
	d.mu.Lock()
	if d.closed || d.epoch != epoch {
		// Stop (or a newer Start) happened while the socket was opening: discard
		// this generation instead of reviving a page that already left.
		d.mu.Unlock()
		_ = browser.Close()
		return errors.New("浏览已取消")
	}
	d.browser = browser
	d.mu.Unlock()
	return nil
}

// Stop ends browsing and releases its sockets.
func (d *RelayDiscovery) Stop() {
	d.mu.Lock()
	d.epoch++
	browser := d.browser
	d.browser = nil
	d.snapshot = discovery.Snapshot{}
	d.view = RelayDiscoveryView{Browsing: false, Candidates: []RelayCandidate{}}
	d.mu.Unlock()
	if browser != nil {
		_ = browser.Close()
	}
}

// View reports the current list. A browsing session that has not received the
// first packet yet is still "browsing", which the UI shows as "正在搜索".
func (d *RelayDiscovery) View() RelayDiscoveryView {
	d.mu.Lock()
	defer d.mu.Unlock()
	view := d.view
	view.Browsing = d.browser != nil
	view.Candidates = make([]RelayCandidate, 0, len(d.snapshot.Candidates))
	mine := d.localShare()
	var known map[string]bool
	if d.known != nil {
		known = d.known()
	}
	for _, candidate := range d.snapshot.Candidates {
		// The host that shares from this same device is never a colleague, and a
		// share already imported as a node is not a new candidate.
		if mine != "" && candidate.ShareID == mine {
			continue
		}
		if known[candidate.ShareID] {
			continue
		}
		if len(view.Candidates) >= maxDiscoveredCandidates {
			break
		}
		// Only a share on this LAN with a well-formed identity can be joined.
		// A public address in an announcement is never listed, let alone paired.
		if len(candidate.Name) > 256 || len(candidate.Address) > 45 || candidate.Port < 1 || candidate.Port > 65535 ||
			!privateHost(candidate.Address) || len(candidate.ShareID) != 22 || candidate.ProtocolVersion <= 0 {
			continue
		}
		view.Candidates = append(view.Candidates, RelayCandidate{
			Name: candidate.Name, Instance: candidate.Instance, Address: candidate.Address,
			Port: candidate.Port, Interface: candidate.Interface, Pairing: candidate.Pairing,
			ShareID: candidate.ShareID, ProtocolVersion: candidate.ProtocolVersion,
		})
	}
	return view
}

// Close is terminal.
func (d *RelayDiscovery) Close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	d.mu.Unlock()
	d.Stop()
}

// ---- pairing -------------------------------------------------------------

// RelayStatus is the receiver block of the snapshot.
type RelayStatus struct {
	Supported bool               `json:"supported"`
	Discovery RelayDiscoveryView `json:"discovery"`
	Pair      RelayPairView      `json:"pair"`
}

// RelayPairState is the lifecycle of one v2 pairing attempt.
type RelayPairState string

const (
	RelayPairIdle     RelayPairState = "idle"
	RelayPairPending  RelayPairState = "pending"
	RelayPairApproved RelayPairState = "approved"
	RelayPairFailed   RelayPairState = "failed"
	RelayPairCanceled RelayPairState = "canceled"
)

// RelayPairView is the progress the host shows. The verification code is the
// short string the two people compare; the token only appears in the finished
// import, never here.
type RelayPairView struct {
	State        RelayPairState `json:"state"`
	Verification string         `json:"verification,omitempty"`
	DeviceID     string         `json:"deviceId,omitempty"`
	ExpiresAtMS  int64          `json:"expiresAtMs,omitempty"`
	Target       string         `json:"target,omitempty"`
	Error        string         `json:"error,omitempty"`
}

// RelayPairing runs one pairing attempt at a time in this core.
type RelayPairing struct {
	mu     sync.Mutex
	view   RelayPairView
	conn   *relay.PairConnection
	cancel context.CancelFunc
	done   chan struct{}
}

func NewRelayPairing() *RelayPairing {
	return &RelayPairing{view: RelayPairView{State: RelayPairIdle}}
}

// Start validates the target and begins the handshake. The PIN is used for
// OPAQUE and never stored or logged. Only one attempt may be live.
func (p *RelayPairing) Start(target relaycontract.PairTarget, pin string) error {
	if len(pin) != maxRelayPairPIN {
		return errors.New("请输入 8 位数字邀请码")
	}
	for _, c := range pin {
		if c < '0' || c > '9' {
			return errors.New("邀请码只能包含数字")
		}
	}
	if !privateHost(target.Host) {
		return errors.New("分享主机必须是局域网地址")
	}
	if target.Port < 1 || target.Port > 65535 || len(target.ShareID) != 22 || len(target.Name) > 64 ||
		len(target.HostName) > lanname.MaxBytes {
		return errors.New("分享主机信息不合法")
	}
	// The share alias travels into the returned code and later names the node;
	// it must follow the same rule the publisher enforces (40 runes / 160 bytes).
	if strings.TrimSpace(target.HostName) != "" {
		if err := lanname.Valid(strings.TrimSpace(target.HostName)); err != nil {
			return err
		}
	}
	p.mu.Lock()
	switch p.view.State {
	case RelayPairPending:
		p.mu.Unlock()
		return errors.New("已有进行中的配对请求")
	case RelayPairApproved:
		// An approved grant that has not been stored yet owns its connection and
		// credential. Starting another one would drop it silently.
		p.mu.Unlock()
		return errors.New("上一次配对已批准，请先完成保存或放弃")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.view = RelayPairView{State: RelayPairPending, Target: target.Host}
	p.conn = nil
	done := make(chan struct{})
	p.done = done
	p.mu.Unlock()

	go p.run(ctx, done, target, pin)
	return nil
}

func (p *RelayPairing) run(ctx context.Context, done chan struct{}, target relaycontract.PairTarget, pin string) {
	defer close(done)
	conn, err := relay.StartPair(ctx, target, pin)
	if err != nil {
		p.finishWith(RelayPairFailed, err.Error(), nil)
		return
	}
	view := conn.View()
	p.mu.Lock()
	if p.cancel == nil { // canceled while the handshake ran
		p.mu.Unlock()
		_ = conn.Close()
		return
	}
	p.conn = conn
	p.view = RelayPairView{State: RelayPairPending, Verification: view.Verification, DeviceID: view.DeviceID,
		ExpiresAtMS: view.ExpiresAt.UnixMilli(), Target: target.Host}
	p.mu.Unlock()
	for {
		if err := ctx.Err(); err != nil {
			_ = conn.Close()
			return
		}
		next, err := conn.Poll()
		if err != nil {
			if ctx.Err() != nil {
				_ = conn.Close()
				return
			}
			p.finishWith(RelayPairFailed, err.Error(), conn)
			return
		}
		switch next.State {
		case "approved", "claimed":
			p.mu.Lock()
			p.view.State = RelayPairApproved
			p.view.Verification = next.Verification
			p.mu.Unlock()
			return
		case "rejected":
			p.finishWith(RelayPairFailed, "对方拒绝了配对请求", conn)
			return
		case "expired":
			p.finishWith(RelayPairFailed, "配对请求已超时", conn)
			return
		default:
			p.mu.Lock()
			p.view.State = RelayPairPending
			p.mu.Unlock()
		}
	}
}

func (p *RelayPairing) finishWith(state RelayPairState, message string, conn *relay.PairConnection) {
	if conn != nil {
		_ = conn.Close()
	}
	p.mu.Lock()
	p.view = RelayPairView{State: state, Error: message, Target: p.view.Target}
	p.conn = nil
	p.mu.Unlock()
}

// View reports the current attempt.
func (p *RelayPairing) View() RelayPairView {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view
}

// Cancel abandons the attempt. The host may already have a pending request; it
// expires on its own.
func (p *RelayPairing) Cancel() {
	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	conn := p.conn
	p.conn = nil
	done := p.done
	p.done = nil
	p.view = RelayPairView{State: RelayPairCanceled}
	p.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}
}

// Finish returns the credential of an approved pairing **without** acknowledging
// it. The host stores the credential first and only then calls Ack, so a failed
// save leaves the attempt retryable instead of losing a grant the host already
// issued.
func (p *RelayPairing) Finish() (RelayImport, error) {
	p.mu.Lock()
	conn := p.conn
	approved := p.view.State == RelayPairApproved
	p.mu.Unlock()
	if !approved || conn == nil {
		return RelayImport{}, errors.New("配对尚未批准")
	}
	code, err := conn.Code()
	if err != nil {
		return RelayImport{}, err
	}
	imported := RelayImport{
		Server: code.Host, Port: code.Port, ShareID: code.ShareID,
		Fingerprint: strings.ToLower(code.Fingerprint), Name: code.Name,
		Version: code.Version, Token: code.Token,
	}
	if imported.Version != 2 || !privateHost(imported.Server) || imported.Token == "" {
		return RelayImport{}, errors.New("配对结果不可用，请重新配对")
	}
	return imported, nil
}

// Ack confirms that the credential is stored. It is the last step and the only
// one that releases the connection.
func (p *RelayPairing) Ack() error {
	p.mu.Lock()
	conn := p.conn
	approved := p.view.State == RelayPairApproved
	if !approved || conn == nil {
		p.mu.Unlock()
		return errors.New("配对尚未批准")
	}
	p.conn = nil
	p.cancel = nil
	p.view = RelayPairView{State: RelayPairIdle}
	p.mu.Unlock()
	ackErr := conn.Ack()
	_ = conn.Close()
	if ackErr != nil {
		return ackErr
	}
	return nil
}

// Close cancels any attempt.
func (p *RelayPairing) Close() { p.Cancel() }

func privateHost(host string) bool {
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil {
		return false
	}
	return modelRFC1918(ip)
}

func modelRFC1918(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	return ip4[0] == 10 || ip4[0] == 172 && ip4[1]&0xf0 == 16 || ip4[0] == 192 && ip4[1] == 168
}
