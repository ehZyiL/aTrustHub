package relay

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/gorilla/websocket"
	"github.com/mythologyli/zju-connect/hublicense"
)

var ErrPeerLicensePaused = errors.New("desktop runtime license paused")

const (
	peerLicensePath           = "/v3/runtime-license"
	peerLicenseHeader         = "Hub-Runtime-Channel"
	peerProofHeader           = "Hub-Runtime-Proof"
	peerLicensePoll           = 2 * time.Second
	peerLicenseWait           = 6 * time.Second
	PeerOperationAuthenticate = "authenticate"
	PeerOperationSession      = "session"
	PeerOperationPair         = "pair"
)

type PeerLicenseOptions struct {
	Trust         *hublicense.Trust
	Active        func() bool
	Sign          func(context.Context, hublicense.Challenge) (hublicense.Proof, error)
	CheckSequence func(context.Context, hublicense.Claims) error
}

type peerLicenseGreeting struct {
	Nonce string `json:"nonce"`
}

type peerLicenseFrame struct {
	Proof  *hublicense.Proof `json:"proof,omitempty"`
	Ticket string            `json:"ticket,omitempty"`
	Nonce  string            `json:"nonce,omitempty"`
}

type peerLicenseSnapshot struct {
	claims   hublicense.Claims
	deadline time.Time
	active   bool
}

type peerLicenseHistory struct {
	claims      hublicense.Claims
	retainUntil int64
}

type PeerLicenseHistory struct {
	mu      sync.Mutex
	entries map[string]peerLicenseHistory
}

type peerLicenseChannel struct {
	ctx    context.Context
	cancel context.CancelFunc
	state  atomic.Pointer[peerLicenseSnapshot]
}

func (history *PeerLicenseHistory) Accept(claims hublicense.Claims) error {
	now := time.Now().Unix()
	if claims.Expires <= now || !claims.Allows("relay.join") || claims.Sequence < 1 || claims.RunID == "" || claims.DeviceID == "" {
		return hublicense.ErrLicense
	}
	key := claims.DeviceID + "/" + claims.RunID
	history.mu.Lock()
	defer history.mu.Unlock()
	for id, previous := range history.entries {
		if previous.retainUntil <= now {
			delete(history.entries, id)
		}
	}
	retainUntil := claims.Expires
	if previous, ok := history.entries[key]; ok {
		if claims.Sequence < previous.claims.Sequence || claims.Subject != previous.claims.Subject || claims.DeviceJKT != previous.claims.DeviceJKT ||
			claims.Confirmation.JKT != previous.claims.Confirmation.JKT ||
			(claims.Sequence == previous.claims.Sequence &&
				(claims.ID != previous.claims.ID || claims.Expires != previous.claims.Expires)) {
			return hublicense.ErrLicense
		}
		if previous.retainUntil > retainUntil {
			retainUntil = previous.retainUntil
		}
	}
	if _, exists := history.entries[key]; !exists && len(history.entries) >= contract.MaxPairedDevices*2 {
		return hublicense.ErrLicense
	}
	if history.entries == nil {
		history.entries = make(map[string]peerLicenseHistory)
	}
	history.entries[key] = peerLicenseHistory{claims: claims, retainUntil: retainUntil}
	return nil
}

func (peer *peerLicenseChannel) usable(active bool) bool {
	snapshot := peer.state.Load()
	now := time.Now()
	return snapshot != nil && (!active || snapshot.active) && peer.ctx.Err() == nil &&
		now.Before(snapshot.deadline) && now.Unix() < snapshot.claims.Expires
}

func (peer *peerLicenseChannel) matches(claims hublicense.Claims) bool {
	snapshot := peer.state.Load()
	if snapshot == nil || !peer.usable(true) {
		return false
	}
	known := snapshot.claims
	return claims.RunID == known.RunID && claims.DeviceID == known.DeviceID && claims.Subject == known.Subject &&
		claims.DeviceJKT == known.DeviceJKT && claims.Confirmation.JKT == known.Confirmation.JKT &&
		(claims.Sequence > known.Sequence || (claims.Sequence == known.Sequence && claims.ID == known.ID && claims.Expires == known.Expires))
}

func (peer *peerLicenseChannel) accept(opts *PeerLicenseOptions, feature string, challenge hublicense.Challenge, frame peerLicenseFrame) error {
	previous := peer.state.Load()
	if frame.Proof == nil {
		if !peer.usable(false) {
			return hublicense.ErrLicense
		}
		paused := *previous
		paused.active = false
		peer.state.Store(&paused)
		return nil
	}
	now := time.Now()
	claims, err := opts.Trust.VerifyProof(challenge, *frame.Proof, now, feature)
	if err != nil {
		return err
	}
	deadline := now.Add(time.Unix(claims.Expires, 0).Sub(now))
	if previous != nil {
		old := previous.claims
		if !peer.usable(false) || claims.Sequence < old.Sequence || claims.RunID != old.RunID || claims.DeviceID != old.DeviceID ||
			claims.Subject != old.Subject || claims.DeviceJKT != old.DeviceJKT || claims.Confirmation.JKT != old.Confirmation.JKT {
			return hublicense.ErrLicense
		}
		if claims.Sequence == old.Sequence {
			if !previous.active || claims.ID != old.ID || claims.Expires != old.Expires {
				return hublicense.ErrLicense
			}
			deadline = previous.deadline
		}
	}
	if opts.CheckSequence != nil {
		if err := opts.CheckSequence(peer.ctx, claims); err != nil {
			return err
		}
	}
	peer.state.Store(&peerLicenseSnapshot{claims: claims, deadline: deadline, active: true})
	return nil
}

func (peer *peerLicenseChannel) monitor() {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	defer peer.cancel()
	var observed time.Time
	for {
		select {
		case <-peer.ctx.Done():
			return
		case now := <-ticker.C:
			if !peer.usable(false) || (!observed.IsZero() && (now.Sub(observed) > 30*time.Second ||
				now.Round(0).Sub(observed.Round(0)) < 0 || (now.Sub(observed)-now.Round(0).Sub(observed.Round(0))).Abs() > 5*time.Second)) {
				return
			}
			observed = now
		}
	}
}

func makePeerChallenge(ws *websocket.Conn, share, nonce, feature string) (hublicense.Challenge, error) {
	wsTLS, ok := ws.UnderlyingConn().(*tls.Conn)
	if !ok || len(nonce) != 43 {
		return hublicense.Challenge{}, hublicense.ErrLicense
	}
	state := wsTLS.ConnectionState()
	return peerTLSChallenge(&state, share, PeerOperationAuthenticate, nonce, feature)
}

func peerTLSChallenge(state *tls.ConnectionState, share, operation, binding, feature string) (hublicense.Challenge, error) {
	if state == nil || state.Version != tls.VersionTLS13 || binding == "" {
		return hublicense.Challenge{}, hublicense.ErrLicense
	}
	data, err := state.ExportKeyingMaterial("EXPORTER-connect-hub-runtime-relay-v3", []byte(share), 32)
	if err != nil {
		return hublicense.Challenge{}, err
	}
	bound := sha256.Sum256(append(data, binding...))
	return hublicense.Challenge{
		Component: "relay-peer-" + feature, Identity: share, Operation: operation, Nonce: base64.RawURLEncoding.EncodeToString(bound[:]),
	}, nil
}

func peerJoinProof(ctx context.Context, opts *PeerLicenseOptions, state *tls.ConnectionState, share, operation, binding string) (hublicense.Proof, error) {
	if !opts.Active() {
		return hublicense.Proof{}, hublicense.ErrLicense
	}
	challenge, err := peerTLSChallenge(state, share, operation, binding, "relay.join")
	if err != nil {
		return hublicense.Proof{}, err
	}
	return opts.Sign(ctx, challenge)
}

func (s *Server) verifyPeerJoinProof(peer *peerLicenseChannel, state *tls.ConnectionState, operation, binding string, proof *hublicense.Proof) bool {
	if peer == nil || proof == nil || !s.peerLicense.Active() {
		return false
	}
	challenge, err := peerTLSChallenge(state, s.shareID, operation, binding, "relay.join")
	if err != nil {
		return false
	}
	claims, err := s.peerLicense.Trust.VerifyProof(challenge, *proof, time.Now(), "relay.join")
	return err == nil && peer.matches(claims)
}

func (s *Server) verifySessionPeer(r *http.Request) bool {
	requestID := r.Header.Get(HeaderRequestID)
	if !r.Close || len(requestID) != 16 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(r.Header.Get(peerProofHeader))
	var proof hublicense.Proof
	return err == nil && decodeStrictJSON(raw, &proof) == nil &&
		s.verifyPeerJoinProof(requestPeer(r), r.TLS, PeerOperationSession, r.URL.Path+"\x00"+requestID, &proof)
}

func signPeerFrame(ctx context.Context, opts *PeerLicenseOptions, ws *websocket.Conn, share, nonce, feature string) (peerLicenseFrame, error) {
	if !opts.Active() {
		return peerLicenseFrame{}, nil
	}
	challenge, err := makePeerChallenge(ws, share, nonce, feature)
	if err != nil {
		return peerLicenseFrame{}, err
	}
	signCtx, cancel := context.WithTimeout(ctx, ControlTimeout)
	defer cancel()
	proof, err := opts.Sign(signCtx, challenge)
	if errors.Is(err, ErrPeerLicensePaused) {
		return peerLicenseFrame{}, nil
	}
	if err != nil {
		return peerLicenseFrame{}, err
	}
	return peerLicenseFrame{Proof: &proof}, nil
}

func writePeerFrame(ws *websocket.Conn, value any) error {
	_ = ws.SetWriteDeadline(time.Now().Add(ControlTimeout))
	return ws.WriteJSON(value)
}

func readPeerFrame(ws *websocket.Conn, value any) error {
	_ = ws.SetReadDeadline(time.Now().Add(peerLicenseWait))
	return ws.ReadJSON(value)
}

func (s *Server) handlePeerLicense(w http.ResponseWriter, r *http.Request) {
	if s.peerLicense == nil {
		http.NotFound(w, r)
		return
	}
	if !s.peerLicense.Active() {
		http.Error(w, "runtime license unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Header.Get(HeaderShareID) != s.shareID {
		writeError(w, NewError(CodeInvalidCredentials, "分享 ID 不匹配"))
		return
	}
	if !s.auth.allow(clientIP(r)) {
		writeError(w, NewError(CodeBusy, "认证请求过于频繁"))
		return
	}
	select {
	case s.peerSlots <- struct{}{}:
		defer func() { <-s.peerSlots }()
	default:
		http.Error(w, "runtime channel unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := promoteConnection(r, connectionControl); err != nil {
		writeError(w, err)
		return
	}
	ws, err := (&websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" }, HandshakeTimeout: ControlTimeout}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(12 << 10)
	ctx, cancel := context.WithCancel(s.root)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
	defer stop()
	peer := &peerLicenseChannel{ctx: ctx, cancel: cancel}
	ticket, err := randomToken()
	if err != nil {
		return
	}
	defer s.peerChannels.Delete(ticket)
	licenseOptions := *s.peerLicense
	if licenseOptions.CheckSequence == nil {
		licenseOptions.CheckSequence = func(_ context.Context, claims hublicense.Claims) error {
			return s.peerHistory.Accept(claims)
		}
	}
	for initial := true; ; initial = false {
		nonce, err := randomToken()
		if err != nil || writePeerFrame(ws, peerLicenseGreeting{Nonce: nonce}) != nil {
			return
		}
		var frame peerLicenseFrame
		joinChallenge, err := makePeerChallenge(ws, s.shareID, nonce, "relay.join")
		if err != nil || readPeerFrame(ws, &frame) != nil || len(frame.Nonce) != 43 || frame.Ticket != "" ||
			peer.accept(&licenseOptions, "relay.join", joinChallenge, frame) != nil {
			return
		}
		response, err := signPeerFrame(ctx, s.peerLicense, ws, s.shareID, frame.Nonce, "relay.share")
		if err != nil || (initial && response.Proof == nil) {
			return
		}
		if initial {
			response.Ticket = ticket
			s.peerChannels.Store(ticket, peer)
			go peer.monitor()
		}
		if writePeerFrame(ws, response) != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(peerLicensePoll):
		}
	}
}

type peerLicenseLink struct {
	ctx    context.Context
	cancel context.CancelFunc
	mutex  sync.Mutex
	ticket string
	peer   *peerLicenseChannel
}

func newPeerLicenseLink() *peerLicenseLink {
	ctx, cancel := context.WithCancel(context.Background())
	return &peerLicenseLink{ctx: ctx, cancel: cancel}
}

func (link *peerLicenseLink) current() string {
	link.mutex.Lock()
	defer link.mutex.Unlock()
	return link.ticket
}

func (link *peerLicenseLink) activePeer() *peerLicenseChannel {
	link.mutex.Lock()
	defer link.mutex.Unlock()
	if link.peer == nil || !link.peer.usable(true) {
		return nil
	}
	return link.peer
}

func (link *peerLicenseLink) connect(ctx context.Context, address, share string, dialer *websocket.Dialer, opts *PeerLicenseOptions) error {
	link.mutex.Lock()
	defer link.mutex.Unlock()
	if link.peer != nil && link.peer.usable(true) {
		return nil
	}
	if link.ctx.Err() != nil || !opts.Active() {
		return hublicense.ErrLicense
	}
	if link.peer != nil {
		link.peer.cancel()
	}
	headers := http.Header{}
	headers.Set(HeaderShareID, share)
	ws, response, err := dialer.DialContext(ctx, "wss://"+address+peerLicensePath, headers)
	if err != nil {
		if response == nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return hostConnectionError(err)
		}
		defer response.Body.Close()
		if response.StatusCode == http.StatusNotFound {
			return NewError(CodeProtocolUnsupported, "分享主机不支持桌面运行许可协议")
		}
		data, _ := readBounded(response.Body, MaxErrorBody)
		return decodeError(response.StatusCode, data)
	}
	lifetime, cancel := context.WithCancel(link.ctx)
	peer := &peerLicenseChannel{ctx: lifetime, cancel: cancel}
	stop := context.AfterFunc(lifetime, func() { _ = ws.Close() })
	stopHandshake := context.AfterFunc(ctx, func() { _ = ws.Close() })
	exchange := func(ctx context.Context) (peerLicenseFrame, error) {
		var hello peerLicenseGreeting
		if err := readPeerFrame(ws, &hello); err != nil {
			return peerLicenseFrame{}, err
		}
		frame, err := signPeerFrame(ctx, opts, ws, share, hello.Nonce, "relay.join")
		if err != nil {
			return peerLicenseFrame{}, err
		}
		frame.Nonce, err = randomToken()
		if err != nil || writePeerFrame(ws, frame) != nil {
			return peerLicenseFrame{}, hublicense.ErrLicense
		}
		var response peerLicenseFrame
		challenge, err := makePeerChallenge(ws, share, frame.Nonce, "relay.share")
		if err != nil || readPeerFrame(ws, &response) != nil || response.Nonce != "" || peer.accept(opts, "relay.share", challenge, response) != nil {
			return peerLicenseFrame{}, hublicense.ErrLicense
		}
		return response, nil
	}
	ws.SetReadLimit(12 << 10)
	first, err := exchange(ctx)
	stopped := stopHandshake()
	if !stopped || err != nil || len(first.Ticket) != 43 {
		cancel()
		return hublicense.ErrLicense
	}
	link.peer, link.ticket = peer, first.Ticket
	go peer.monitor()
	go func() {
		defer cancel()
		defer stop()
		defer ws.Close()
		for lifetime.Err() == nil {
			if frame, err := exchange(lifetime); err != nil || frame.Ticket != "" {
				return
			}
		}
	}()
	return nil
}

type peerChannelKey struct{}

type peerLicenseConn struct {
	net.Conn
	stop func() bool
}

func (conn *peerLicenseConn) Close() error {
	conn.stop()
	return conn.Conn.Close()
}

func (conn *peerLicenseConn) CloseWrite() error {
	return CloseWrite(conn.Conn)
}

func requestPeer(r *http.Request) *peerLicenseChannel {
	peer, _ := r.Context().Value(peerChannelKey{}).(*peerLicenseChannel)
	return peer
}

func (s *Server) requirePeer(w http.ResponseWriter, r *http.Request, active bool) (*http.Request, bool) {
	if s.peerLicense == nil {
		return r, true
	}
	ticket := r.Header.Get(peerLicenseHeader)
	value, ok := s.peerChannels.Load(ticket)
	if !ok || !value.(*peerLicenseChannel).usable(active) {
		writeError(w, NewError(CodeInvalidCredentials, "缺少有效的桌面运行许可"))
		return r, false
	}
	return r.WithContext(context.WithValue(r.Context(), peerChannelKey{}, value)), true
}
