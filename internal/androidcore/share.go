package androidcore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/lanname"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/relay"
	relayadapter "github.com/ehzyil/connect-hub/internal/relay/adapter"
	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/relay/discovery"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

// Stable share failure reasons. The host maps these codes to its own strings.
var (
	// ErrShareLANUnavailable means no usable LAN address is known right now.
	ErrShareLANUnavailable = errors.New("没有可用的局域网地址，请连接 Wi-Fi 或以太网")
	// ErrShareLANChanged means the address the identity was pinned to is gone.
	ErrShareLANChanged = errors.New("局域网地址已变化，请关闭共享后重新开启并重新分发口令")
	// ErrShareResumeRequired means a startup pause or a LAN change stopped the
	// share and only an explicit resume may start it again.
	ErrShareResumeRequired = errors.New("分享已暂停；应用重启或局域网变化后必须手动恢复")
	// ErrShareNotRetryable means the current failure has no automatic retry.
	ErrShareNotRetryable = errors.New("当前失败不能通过重试处理")
	// ErrShareNotRunning means a code was requested from a share that is not
	// running, so it could not be used anyway.
	ErrShareNotRunning = errors.New("共享尚未运行")
)

// SharePairView is the Android shape of a pairing response. The PIN exists only
// in the answer to an explicit create; every other operation returns none.
type SharePairView struct {
	Invitation *SharePairInvitation `json:"invitation,omitempty"`
	PIN        string               `json:"pin,omitempty"`
	Requests   []SharePairRequest   `json:"requests"`
	Devices    []SharePairedDevice  `json:"devices"`
}

type SharePairInvitation struct {
	ID        string `json:"id"`
	ExpiresMS int64  `json:"expiresMs"`
	Capacity  int    `json:"capacity"`
	Approved  int    `json:"approved"`
	Cancelled bool   `json:"cancelled"`
}

type SharePairRequest struct {
	ID           string `json:"id"`
	DeviceID     string `json:"deviceId"`
	Name         string `json:"name"`
	Source       string `json:"source"`
	Verification string `json:"verification"`
	State        string `json:"state"`
	ExpiresMS    int64  `json:"expiresMs"`
}

type SharePairedDevice struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ApprovedMS int64  `json:"approvedMs"`
	RequestID  string `json:"requestId,omitempty"`
}

func sharePairView(v relaycontract.PairView, includePIN bool) SharePairView {
	millis := func(value time.Time) int64 {
		if value.IsZero() {
			return 0
		}
		return value.UnixMilli()
	}
	view := SharePairView{Requests: []SharePairRequest{}, Devices: []SharePairedDevice{}}
	if includePIN {
		view.PIN = v.PIN
	}
	if v.Invitation != nil {
		view.Invitation = &SharePairInvitation{
			ID:        v.Invitation.ID,
			ExpiresMS: millis(v.Invitation.ExpiresAt),
			Capacity:  v.Invitation.Capacity,
			Approved:  v.Invitation.Approved,
			Cancelled: v.Invitation.Cancelled,
		}
	}
	for _, request := range v.Requests {
		view.Requests = append(view.Requests, SharePairRequest{
			ID: request.ID, DeviceID: request.DeviceID, Name: request.Name, Source: request.Source,
			Verification: request.Verification, State: request.State, ExpiresMS: millis(request.ExpiresAt),
		})
	}
	for _, device := range v.Devices {
		view.Devices = append(view.Devices, SharePairedDevice{
			ID: device.ID, Name: device.Name, ApprovedMS: millis(device.ApprovedAt), RequestID: device.RequestID,
		})
	}
	return view
}

// ShareHost owns the in-process LAN share of the Android core. It binds the
// relay controller to the host-reported LAN snapshot, applies the Android
// startup/LAN-change policy and keeps the DNS-SD announcement following the
// share. It never opens a listener on its own.
type ShareHost struct {
	runID string
	store *store.Store
	nets  *ShareNetwork
	ctrl  *relay.Controller
	disc  *shareDiscovery
	logf  func(string, ...any)

	mu sync.Mutex
	// discoveryMu orders "decide and announce" against "disable and withdraw":
	// a stale sync must never revive a publication the user just stopped.
	discoveryMu     sync.Mutex
	lanInvalidated  bool
	pausePending    bool
	lanGeneration   uint64
	startupPaused   bool
	discoveryReason string
	closed          bool
}

// ShareStatus is the snapshot the UI reads. It never contains the bearer token,
// a pairing PIN or a certificate private key.
type ShareStatus struct {
	View           ShareView          `json:"view"`
	LANInvalidated bool               `json:"lanInvalidated"`
	LANGeneration  uint64             `json:"lanGeneration"`
	LANAddresses   []ShareLANAddress  `json:"lanAddresses"`
	Discovery      ShareDiscoveryView `json:"discovery"`
	StartupPaused  bool               `json:"startupPaused"`
}

// ShareView is the Android shape of the controller view. It is a separate DTO
// on purpose: the desktop sidecar wire (relay-process-v2) keeps its own field
// names, and the host reads a stable lowerCamel document instead.
type ShareView struct {
	Pairing               bool   `json:"pairing"`
	Paused                bool   `json:"paused"`
	Enabled               bool   `json:"enabled"`
	State                 string `json:"state"`
	Operation             uint64 `json:"operation"`
	PointID               string `json:"pointId"`
	PointName             string `json:"pointName"`
	Interface             string `json:"interface"`
	Address               string `json:"address"`
	Port                  int    `json:"port"`
	Clients               int    `json:"clients"`
	StartedAtMS           int64  `json:"startedAtMs"`
	CertExpiryMS          int64  `json:"certExpiryMs"`
	Failure               string `json:"failure"`
	FailureCode           string `json:"failureCode"`
	CleanupPending        bool   `json:"cleanupPending"`
	SecretDeletionPending bool   `json:"secretDeletionPending"`
	DiscoveryEnabled      bool   `json:"discoveryEnabled"`
	DiscoveryName         string `json:"discoveryName"`
}

func shareView(v relaycontract.View) ShareView {
	millis := func(value time.Time) int64 {
		if value.IsZero() {
			return 0
		}
		return value.UnixMilli()
	}
	return ShareView{
		Pairing:               v.Pairing,
		Paused:                v.Paused,
		Enabled:               v.Enabled,
		State:                 string(v.State),
		Operation:             v.Operation,
		PointID:               v.PointID,
		PointName:             v.PointName,
		Interface:             v.Interface,
		Address:               v.Address,
		Port:                  v.Port,
		Clients:               v.Clients,
		StartedAtMS:           millis(v.StartedAt),
		CertExpiryMS:          millis(v.CertExpiry),
		Failure:               v.Failure,
		FailureCode:           v.FailureCode,
		CleanupPending:        v.CleanupPending,
		SecretDeletionPending: v.SecretDeletionPending,
		DiscoveryEnabled:      v.DiscoveryEnabled,
		DiscoveryName:         v.DiscoveryName,
	}
}

// ShareLANAddress is one selectable LAN address. The handle is not exposed: the
// user picks an address, and the generation guard belongs to the core.
type ShareLANAddress struct {
	Interface string `json:"interface"`
	IPv4      string `json:"ipv4"`
	Subnet    string `json:"subnet,omitempty"`
}

// ShareDiscoveryView is the publication state. Failure is empty unless the
// publisher could not announce a running share.
type ShareDiscoveryView struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	Failure string `json:"failure,omitempty"`
	// Reason explains why a running share is not announced. It never contains a
	// credential, only the decision the host made.
	Reason     string `json:"reason,omitempty"`
	Suppressed bool   `json:"suppressed"`
}

// SharePersistence is the configuration side of the share controller. Android
// routes the write through appcore's ConfigService so the service applies the
// new revision; a direct store write would leave resources.page and the capture
// planner looking at a superseded revision (the "连接信息已更新" loop).
type SharePersistence interface {
	relaycontract.Persistence
}

// serviceShareStore commits share settings through the configuration service and
// keeps the secret and device access of the ordinary relay adapter.
type serviceShareStore struct {
	store.RelayShareStore
	commit func(uint64, func(*model.Config) error) error
}

func (s serviceShareStore) SaveShareSettings(settings relaycontract.Settings) error {
	if s.commit == nil {
		return s.RelayShareStore.SaveShareSettings(settings)
	}
	// The service applies the configuration synchronously, so the revision the
	// next IPC command reads is already the applied one.
	return s.commit(0, func(cfg *model.Config) error {
		store.ApplyShareSettings(cfg, settings)
		return nil
	})
}

// NewShareHost builds the controller and its discovery publisher. It does not
// start a listener. The caller must already have persisted the startup pause so
// a restored intent stays paused.
func NewShareHost(ctx context.Context, runID string, st *store.Store, manager *vpn.Manager, commit func(uint64, func(*model.Config) error) error, logf func(string, ...any), notify func()) (*ShareHost, error) {
	if st == nil || manager == nil {
		return nil, errors.New("分享组件缺少配置或会话")
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if notify == nil {
		notify = func() {}
	}
	nets := NewShareNetwork(runID, notify)
	h := &ShareHost{runID: runID, store: st, nets: nets, logf: logf}
	publisher := discovery.NewPublisher(discovery.PublisherOptions{
		Backend:  discovery.NewMDNSBackend(func(format string, args ...any) { logf("[局域网发现] "+format, args...) }),
		Logf:     func(format string, args ...any) { logf("[局域网发现] "+format, args...) },
		OnChange: func(discovery.Status) { notify() },
	})
	h.disc = &shareDiscovery{pub: publisher, logf: logf}
	h.ctrl = relay.NewController(
		serviceShareStore{RelayShareStore: store.RelayShareStore{Store: st}, commit: commit},
		relayadapter.SourceAdapter{Acquire: shareSource(manager), Config: st.Config},
		nets,
		logf,
		func() {
			// The controller published a new view. Re-sync the announcement from
			// its own goroutine and let the UI read the new snapshot.
			go h.syncDiscovery()
			notify()
		},
	)
	// Restore only normalizes the persisted intent. An enabled share is paused
	// by the startup policy, so this cannot open a listener.
	if err := h.ctrl.Restore(ctx); err != nil {
		logf("[局域网分享] 恢复意图失败：%v", err)
	}
	h.syncDiscovery()
	return h, nil
}

// shareSource binds one access point for sharing. It never returns a typed nil
// together with an error: the controller closes whatever it receives on the
// error path.
func shareSource(manager *vpn.Manager) func(context.Context, string) (relaycontract.Source, error) {
	return func(ctx context.Context, id string) (relaycontract.Source, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if manager == nil {
			return nil, relaycontract.ErrPointNotReady
		}
		src, err := manager.AcquireRelayShareSource(id)
		if err == nil && src == nil {
			err = relaycontract.ErrPointNotReady
		}
		if err != nil {
			if errors.Is(err, vpn.ErrRelaySourceUnavailable) {
				return nil, relaycontract.ErrPointNotReady
			}
			return nil, err
		}
		return src, nil
	}
}

// LocalShareID is the identity this device announces, so the receiver never
// lists or pairs with its own share.
func (h *ShareHost) LocalShareID() string { return h.ctrl.Settings().ShareID }

// KnownRelayShares lists the shares already imported as lan_relay nodes. A
// colleague who is already added must not keep appearing as a new candidate.
func (h *ShareHost) KnownRelayShares() map[string]bool {
	known := map[string]bool{}
	if h.store == nil {
		return known
	}
	for _, point := range h.store.Config().Points {
		if point.Protocol == model.ProtocolLANRelay && point.Relay != nil && point.Relay.ShareID != "" {
			known[point.Relay.ShareID] = true
		}
	}
	return known
}

// LANInterfaces is the host-reported LAN view the receiver browser runs on. The
// core never enumerates interfaces itself (Android may refuse netlink).
func (h *ShareHost) LANInterfaces() []discovery.Interface { return h.nets.DiscoveryInterfaces() }

// StartupPaused records that the launch converted an enabled share to paused.
func (h *ShareHost) StartupPaused(paused bool) {
	h.mu.Lock()
	h.startupPaused = paused
	h.mu.Unlock()
}

// Status returns the UI snapshot.
func (h *ShareHost) Status() ShareStatus {
	h.mu.Lock()
	invalidated, generation, startup := h.lanInvalidated, h.lanGeneration, h.startupPaused
	h.mu.Unlock()
	status := ShareStatus{
		View:           shareView(h.ctrl.View()),
		LANInvalidated: invalidated,
		LANGeneration:  generation,
		Discovery:      h.disc.view(),
		StartupPaused:  startup,
	}
	h.mu.Lock()
	status.Discovery.Reason = h.discoveryReason
	h.mu.Unlock()
	for _, iface := range h.nets.DiscoveryInterfaces() {
		status.LANAddresses = append(status.LANAddresses, ShareLANAddress{Interface: iface.Name, IPv4: iface.IPv4, Subnet: iface.Subnet})
	}
	if status.LANAddresses == nil {
		status.LANAddresses = []ShareLANAddress{}
	}
	return status
}

// Candidates applies one host LAN snapshot. A new generation invalidates the
// running instance before anything else can dial it, then pauses the share and
// waits for the user: a LAN change is never migrated transparently.
func (h *ShareHost) Candidates(snapshot ShareCandidateSnapshot) (ShareStatus, error) {
	changed, err := h.nets.Update(snapshot)
	if err != nil {
		return h.Status(), err
	}
	h.mu.Lock()
	if changed {
		h.lanGeneration = snapshot.Generation
	}
	pending := h.pausePending
	h.mu.Unlock()
	if !changed && !pending {
		return h.Status(), nil
	}
	view := h.ctrl.View()
	// Any enabled, unpaused share is stopped: a Waiting instance would
	// otherwise re-bind by itself when the new list is picked up. A pending
	// pause from an earlier failed attempt is retried even without a change.
	needPause := pending || (view.Enabled && !view.Paused)
	if changed {
		h.logf("[局域网分享] 局域网候选已变化（代次 %d）", snapshot.Generation)
		// Withdraw a publication the new list cannot back, whether or not a share
		// is currently running.
		h.syncDiscovery()
	}
	if !needPause {
		return h.Status(), nil
	}
	// Only an instance that was actually serving is invalidated for the user.
	h.mu.Lock()
	h.lanInvalidated = true
	h.mu.Unlock()
	return h.enforceLANPause()
}

// enforceLANPause stops the instance without letting the IPC command's
// cancellation abort it. When the pause cannot be confirmed, the instance is
// stopped through Suspend as a fallback and the pause stays pending for the next
// snapshot; the host treats a returned error as "close this core".
func (h *ShareHost) enforceLANPause() (ShareStatus, error) {
	budget, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.ctrl.PauseSharing(budget); err != nil {
		h.mu.Lock()
		h.pausePending = true
		h.mu.Unlock()
		h.logf("[局域网分享] 暂停失败，改用 Suspend 停止实例：%v", err)
		if suspendErr := h.ctrl.Suspend(budget); suspendErr != nil {
			return h.Status(), errors.Join(err, suspendErr)
		}
		return h.Status(), err
	}
	h.mu.Lock()
	h.pausePending = false
	h.mu.Unlock()
	return h.Status(), nil
}

// Enable starts sharing. Every field is validated here, not only in the UI.
func (h *ShareHost) Enable(ctx context.Context, opts relaycontract.EnableOptions) (ShareStatus, error) {
	if err := ctx.Err(); err != nil {
		return h.Status(), err
	}
	if opts.PointID == "" {
		return h.Status(), errors.New("请选择要共享的接入点")
	}
	if opts.Port != 0 && (opts.Port < 1 || opts.Port > 65535) {
		return h.Status(), errors.New("分享端口必须在 1–65535 之间")
	}
	if name := strings.TrimSpace(opts.DiscoveryName); name != "" {
		if err := lanname.Valid(name); err != nil {
			return h.Status(), err
		}
	}
	candidates := h.nets.LANCandidates()
	if len(candidates) == 0 {
		return h.Status(), ErrShareLANUnavailable
	}
	if opts.PreferredIPv4 != "" {
		if !h.nets.Has(opts.PreferredIPv4) {
			return h.Status(), errors.New("所选局域网地址已失效，请重新选择")
		}
	}
	if err := h.ctrl.Enable(ctx, opts); err != nil {
		return h.Status(), err
	}
	// A new enable is a fresh decision: an earlier "stop publishing, the save
	// failed" suppression must not survive it.
	h.disc.resume()
	h.mu.Lock()
	h.lanInvalidated = false
	h.startupPaused = false
	h.lanGeneration = h.nets.Generation()
	h.mu.Unlock()
	h.syncDiscovery()
	return h.Status(), nil
}

// Pause stops serving and keeps the identity and device authorizations.
func (h *ShareHost) Pause(ctx context.Context) (ShareStatus, error) {
	if err := h.ctrl.PauseSharing(ctx); err != nil {
		return h.Status(), err
	}
	h.syncDiscovery()
	return h.Status(), nil
}

// Resume reuses the persisted identity only when the address it pinned is still
// present. A changed address requires closing the share so a new certificate and
// a new code are issued.
func (h *ShareHost) Resume(ctx context.Context) (ShareStatus, error) {
	if err := ctx.Err(); err != nil {
		return h.Status(), err
	}
	settings := h.ctrl.Settings()
	if !settings.Enabled {
		return h.Status(), errors.New("共享未开启")
	}
	if len(h.nets.LANCandidates()) == 0 {
		return h.Status(), ErrShareLANUnavailable
	}
	if settings.PreferredIPv4 != "" && !h.nets.Has(settings.PreferredIPv4) {
		return h.Status(), fmt.Errorf("%w（%s 已不在当前网络）", ErrShareLANChanged, settings.PreferredIPv4)
	}
	if err := h.ctrl.ResumeSharing(ctx); err != nil {
		return h.Status(), err
	}
	h.mu.Lock()
	h.lanInvalidated = false
	h.lanGeneration = h.nets.Generation()
	h.startupPaused = false
	h.mu.Unlock()
	h.syncDiscovery()
	return h.Status(), nil
}

// Disable closes the share and deletes its identity. A refused secret deletion
// is reported instead of claiming that everything was removed.
func (h *ShareHost) Disable(ctx context.Context) (ShareStatus, error) {
	h.discoveryMu.Lock()
	h.disc.withdraw()
	h.discoveryMu.Unlock()
	err := h.ctrl.Disable(ctx)
	h.syncDiscovery()
	if err != nil {
		return h.Status(), err
	}
	return h.Status(), nil
}

// Code returns the v1 share code of the running instance only.
func (h *ShareHost) Code() (string, error) {
	code, err := h.ctrl.ShareCode()
	if err != nil {
		return "", ErrShareNotRunning
	}
	return code, nil
}

// Retry follows the failure code. It never bypasses the startup or LAN-change
// pause: only a close whose durable state failed is retried without asking the
// user to resume.
func (h *ShareHost) Retry(ctx context.Context) (ShareStatus, error) {
	view := h.ctrl.View()
	h.mu.Lock()
	invalidated, startup := h.lanInvalidated, h.startupPaused
	h.mu.Unlock()
	switch {
	case !view.Enabled:
		switch view.FailureCode {
		case "persist":
			if err := h.ctrl.RetryPersistDisable(); err != nil {
				return h.Status(), err
			}
			return h.Status(), nil
		case "secrets":
			if err := h.ctrl.RetryDropSecrets(); err != nil {
				return h.Status(), err
			}
			return h.Status(), nil
		}
		return h.Status(), ErrShareNotRetryable
	case view.Paused || invalidated || startup:
		return h.Status(), ErrShareResumeRequired
	}
	if err := h.ctrl.Retry(ctx); err != nil {
		return h.Status(), err
	}
	h.syncDiscovery()
	return h.Status(), nil
}

// SetDiscovery changes the announcement preference. Turning it off withdraws
// the announcement before the preference is written, so a failed save cannot
// leave a share broadcasting after the user said stop.
func (h *ShareHost) SetDiscovery(ctx context.Context, enabled bool, name string) (ShareStatus, error) {
	if err := ctx.Err(); err != nil {
		return h.Status(), err
	}
	name = strings.TrimSpace(name)
	if name != "" {
		if err := lanname.Valid(name); err != nil {
			return h.Status(), err
		}
	}
	if enabled {
		if err := h.ctrl.SetDiscovery(true, name); err != nil {
			return h.Status(), err
		}
		h.discoveryMu.Lock()
		h.disc.resume()
		h.discoveryMu.Unlock()
		h.syncDiscovery()
		return h.Status(), nil
	}
	// The lock makes "suppress and withdraw" one step with respect to a sync
	// that already read the running snapshot: that sync either publishes before
	// this point or is refused afterwards.
	h.discoveryMu.Lock()
	h.disc.suppress(h.ctrl.View().Operation)
	h.disc.withdraw()
	h.discoveryMu.Unlock()
	if err := h.ctrl.SetDiscovery(false, name); err != nil {
		return h.Status(), fmt.Errorf("发现已停止，但偏好未保存：%w", err)
	}
	return h.Status(), nil
}

// RetryDiscoveryPreference re-attempts the write that failed after a switch-off.
func (h *ShareHost) RetryDiscoveryPreference(ctx context.Context) (ShareStatus, error) {
	if err := ctx.Err(); err != nil {
		return h.Status(), err
	}
	name := h.ctrl.Settings().DiscoveryName
	if err := h.ctrl.SetDiscovery(false, name); err != nil {
		return h.Status(), err
	}
	h.disc.resume()
	return h.Status(), nil
}

// Pair runs one bounded pairing command. The PIN only travels back from the
// create operation; a list, approve or reject response never re-announces it.
func (h *ShareHost) Pair(ctx context.Context, operation, id string) (SharePairView, error) {
	switch operation {
	case "list", "create", "cancel", "approve", "reject", "revoke", "revoke-all":
	default:
		return SharePairView{}, coreipc.ErrProtocol
	}
	if id != "" && (len(id) > 128 || strings.ContainsAny(id, "\x00\n\r")) {
		return SharePairView{}, coreipc.ErrProtocol
	}
	view, err := h.ctrl.PairControl(ctx, relaycontract.PairCommand{Operation: operation, ID: id})
	if err != nil {
		return SharePairView{}, err
	}
	return sharePairView(view, operation == "create"), nil
}

// syncDiscovery follows the running share. A share that is not Running, a
// suppressed run and an unusable announcement all withdraw instead of guessing.
func (h *ShareHost) syncDiscovery() {
	h.discoveryMu.Lock()
	defer h.discoveryMu.Unlock()
	h.setDiscoveryReason("")
	if h.disc == nil || h.ctrl == nil {
		h.setDiscoveryReason("分享组件未初始化")
		return
	}
	view := h.ctrl.View()
	if h.disc.isSuppressed(view.Operation) {
		h.setDiscoveryReason("发现已被关闭；本次运行不会自动恢复广播")
		h.disc.withdraw()
		return
	}
	snapshot, ok := h.ctrl.DiscoverySnapshot()
	if !ok {
		reason := "分享未运行"
		switch {
		case !view.Enabled:
			reason = "分享未启用"
		case view.Paused:
			reason = "分享已暂停"
		case view.State != relaycontract.StateRunning:
			reason = "分享尚未进入运行状态（" + string(view.State) + "）"
		}
		if view.Failure != "" {
			reason += "：" + view.Failure
		}
		h.setDiscoveryReason(reason)
		h.disc.withdraw()
		return
	}
	iface, found := h.nets.Interface(snapshot.InterfaceName)
	if !found {
		// The recorded interface name may be stale while the pinned address is
		// still current; the certificate and the listener follow the address.
		iface, found = h.nets.InterfaceByAddress(snapshot.Address)
	}
	if !found {
		// The host no longer reports the bound interface: publishing an address
		// that no local interface owns would be a lie.
		reason := "绑定的网卡不在当前局域网候选中"
		if names := h.nets.Names(); len(names) > 0 {
			reason += "（当前：" + strings.Join(names, "，") + "）"
		} else {
			reason += "（当前没有可用的局域网地址）"
		}
		h.setDiscoveryReason(reason)
		h.logf("[局域网发现] %s", reason)
		h.disc.withdraw()
		return
	}
	announcement, err := shareAnnouncement(snapshot, iface)
	if err != nil {
		h.setDiscoveryReason("公告不可用：" + err.Error())
		h.logf("[局域网发现] 公告不可用：%v", err)
		h.disc.withdraw()
		return
	}
	h.disc.publish(announcement)
}

// setDiscoveryReason records why the last sync did or did not announce. It is
// shown next to "未广播" so the reason is never a mystery again.
func (h *ShareHost) setDiscoveryReason(reason string) {
	if len(reason) > 300 {
		reason = reason[:300]
	}
	h.mu.Lock()
	h.discoveryReason = reason
	h.mu.Unlock()
}

// Close withdraws the announcement, then stops serving. It keeps the enable
// intent like the desktop shutdown.
func (h *ShareHost) Close(ctx context.Context) error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	h.mu.Unlock()
	h.disc.close(ctx)
	return h.ctrl.Shutdown(ctx)
}

// shareAnnouncement turns one running snapshot into the DNS-SD announcement.
// The default alias is derived from the share ID only; the pairing bit is the
// controller's own capability, so a Windows browser only offers pairing when the
// Android host can actually complete it.
func shareAnnouncement(snapshot relaycontract.DiscoveryAnnouncement, iface discovery.Interface) (discovery.Announcement, error) {
	name := strings.TrimSpace(snapshot.Name)
	if name == "" {
		name = model.DefaultDiscoveryName(snapshot.ShareID)
	}
	announcement := discovery.Announcement{
		Generation:      snapshot.Generation,
		ShareID:         snapshot.ShareID,
		Name:            name,
		ProtocolVersion: snapshot.ProtocolVersion,
		Pairing:         snapshot.Pairing,
		Interface:       iface,
		Address:         snapshot.Address,
		Port:            snapshot.Port,
	}
	if err := announcement.Validate(); err != nil {
		return discovery.Announcement{}, err
	}
	return announcement, nil
}

// shareDiscovery is the publisher plus the "the user stopped it but the save
// failed" suppression, which belongs to one share instance.
type sharePublisher interface {
	Set(discovery.Announcement)
	Clear()
	Status() discovery.Status
	Close(context.Context) error
}

type shareDiscovery struct {
	pub  sharePublisher
	logf func(string, ...any)

	mu            sync.Mutex
	suppressed    bool
	suppressedGen uint64
	lastFailure   string
}

func (d *shareDiscovery) publish(a discovery.Announcement) {
	d.mu.Lock()
	failure := d.lastFailure
	d.mu.Unlock()
	if failure != "" {
		d.logf("[局域网发现] 公告仍不可用：%s", failure)
	}
	d.pub.Set(a)
}

func (d *shareDiscovery) withdraw() {
	if d == nil || d.pub == nil {
		return
	}
	d.pub.Clear()
}

func (d *shareDiscovery) suppress(generation uint64) {
	d.mu.Lock()
	d.suppressed, d.suppressedGen = true, generation
	d.mu.Unlock()
}

func (d *shareDiscovery) resume() {
	d.mu.Lock()
	d.suppressed, d.suppressedGen = false, 0
	d.mu.Unlock()
}

// isSuppressed reports whether this generation is still suppressed. A new share
// instance is a new decision and does not inherit the suppression.
func (d *shareDiscovery) isSuppressed(generation uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.suppressed {
		return false
	}
	if d.suppressedGen != 0 && generation != d.suppressedGen {
		d.suppressed, d.suppressedGen = false, 0
		return false
	}
	return true
}

func (d *shareDiscovery) view() ShareDiscoveryView {
	status := d.pub.Status()
	view := ShareDiscoveryView{State: string(status.State), Message: status.Message}
	d.mu.Lock()
	view.Suppressed = d.suppressed
	if status.State == discovery.StatusFailed && status.Message != "" {
		view.Failure = status.Message
	}
	d.mu.Unlock()
	return view
}

func (d *shareDiscovery) close(ctx context.Context) {
	if d == nil || d.pub == nil {
		return
	}
	d.withdraw()
	budget, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = d.pub.Close(budget)
}
