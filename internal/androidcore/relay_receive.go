package androidcore

import (
	"encoding/hex"
	"errors"
	"net"
	"strings"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/lanname"
	"github.com/ehzyil/connect-hub/internal/model"
	relayadapter "github.com/ehzyil/connect-hub/internal/relay/adapter"
	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

// RelayImport is the parsed form of one pasted v1 share code. The token is
// returned exactly once so the host can store it in its own credential scope;
// the core never logs it and never writes it into the configuration.
type RelayImport struct {
	Server      string `json:"server"`
	Port        int    `json:"port"`
	ShareID     string `json:"shareId"`
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	Token       string `json:"token"`
}

// ParseRelayCode parses one pasted v1 share code into the fields a lan_relay
// point needs. Only a private IPv4 host, a pinned certificate and a well-formed
// token are accepted: the receiving side must never import a public relay.
func ParseRelayCode(text string) (RelayImport, error) {
	if len(text) > 8192 {
		return RelayImport{}, errors.New("分享口令过长")
	}
	code, err := relaycontract.ParseShareCode(strings.TrimSpace(text))
	if err != nil {
		return RelayImport{}, err
	}
	if code.Version != relaycontract.ShareVersion {
		return RelayImport{}, errors.New("只支持 v1 分享口令")
	}
	if !model.ValidShareID(code.ShareID) {
		return RelayImport{}, errors.New("分享 ID 格式无效")
	}
	if !model.ValidShareToken(code.Token) {
		return RelayImport{}, errors.New("分享口令缺少有效的访问令牌")
	}
	ip := net.ParseIP(code.Host)
	if ip == nil || ip.To4() == nil || !model.RFC1918(ip) {
		return RelayImport{}, errors.New("分享主机必须是局域网（RFC1918）地址")
	}
	if code.Port < 1 || code.Port > 65535 {
		return RelayImport{}, errors.New("分享端口无效")
	}
	if parsed, err := hex.DecodeString(code.Fingerprint); err != nil || len(parsed) != 32 || len(code.Fingerprint) != 64 {
		return RelayImport{}, errors.New("分享口令的证书指纹无效")
	}
	name := strings.TrimSpace(code.Name)
	if len(name) > 256 {
		return RelayImport{}, errors.New("分享名称过长")
	}
	return RelayImport{
		Server:      code.Host,
		Port:        code.Port,
		ShareID:     code.ShareID,
		Fingerprint: strings.ToLower(code.Fingerprint),
		Name:        name,
		Version:     code.Version,
		Token:       code.Token,
	}, nil
}

// relayRegistration builds the in-process receiver connector. It reuses the
// strict adapter (mapped DNS and per-target dialing) and persists the resource
// history before any authorization is announced; a refused write fails the
// connection instead of trusting an unrecorded snapshot.
// relayRegistration reuses the strict adapter in-process. The receiver's own
// socket leaves through the physical network because the VpnService always
// excludes this application's UID (the §6 exit model); no per-process network
// binding is added here.
func relayRegistration(st *store.Store, manager func() *vpn.Manager) vpn.Registration {
	return vpn.Registration{
		Protocol: model.ProtocolLANRelay,
		Connect:  relayadapter.NewConnector(relayadapter.Options{SaveSnapshot: saveRelaySnapshot(st, manager)}),
	}
}

// saveRelaySnapshot is the connector's persistence hook. It runs before a
// snapshot may be announced, so the attribution history and the protection gate
// exist even if the process dies right after going online.
func saveRelaySnapshot(st *store.Store, manager func() *vpn.Manager) func(string, relaycontract.RelaySnapshotSource, *workeripc.ResourceSnapshot) error {
	return func(pointID string, source relaycontract.RelaySnapshotSource, resources *workeripc.ResourceSnapshot) error {
		if resources == nil {
			return nil
		}
		write, err := st.SaveRelayKnown(pointID, store.RelaySource{
			ShareID: source.ShareID, Fingerprint: source.Fingerprint,
			Label: source.Fingerprint + "/" + source.ShareID,
		}, resources)
		mgr := manager()
		if err != nil {
			// A deleted or re-imported node is dropped; any other failure
			// keeps the protection gap visible and the node out of the
			// automatic login set.
			if mgr != nil && !errors.Is(err, store.ErrRelayKnownStaleSource) {
				mgr.BlockRelayAutoConnect(pointID, true)
			}
			return err
		}
		// Seed the gate now, not only on the next start: a target this
		// snapshot used to own must never fall back to the direct network
		// while the session is live.
		if mgr != nil {
			if write.Incomplete {
				mgr.SeedRelayKnownIncomplete(pointID, resources)
			} else {
				mgr.SeedRelayKnown(pointID, resources)
			}
		}
		initialized, unconfirmed := false, false
		config := st.Config()
		if point := config.Find(pointID); point != nil && point.Relay != nil {
			initialized = point.Relay.HistoryInitialized
			unconfirmed = point.Relay.Version == 2 && point.Relay.PairingUnconfirmed
		}
		if !initialized || unconfirmed {
			// A verified snapshot confirms the grant and says the history
			// now exists. Both are persisted before the snapshot counts as
			// authorized; a refused write fails the session instead.
			if err := st.SetRelayHistoryInitialized(pointID); err != nil {
				return err
			}
		}
		return nil
	}
}

// seedRelayHistory loads the persisted attribution before any relay node starts.
// A missing or unreadable history keeps the node out of the automatic login set
// and keeps the direct-dial gate closed, exactly like the desktop host.
func seedRelayHistory(st *store.Store, manager *vpn.Manager) {
	if st == nil || manager == nil {
		return
	}
	for _, point := range st.Config().Points {
		if point.Protocol != model.ProtocolLANRelay {
			continue
		}
		known, err := st.LoadRelayKnown(point.ID)
		if err != nil || known == nil || known.Resources == nil {
			manager.BlockRelayAutoConnect(point.ID, true)
			continue
		}
		if known.Incomplete {
			manager.SeedRelayKnownIncomplete(point.ID, known.Resources)
		} else {
			manager.SeedRelayKnown(point.ID, known.Resources)
		}
	}
}

// relayStatus is the receiver block the host renders.
func relayStatus(discovery *RelayDiscovery, pairing *RelayPairing) RelayStatus {
	status := RelayStatus{Supported: true, Discovery: RelayDiscoveryView{Candidates: []RelayCandidate{}}, Pair: RelayPairView{State: RelayPairIdle}}
	if discovery != nil {
		status.Discovery = discovery.View()
	}
	if pairing != nil {
		status.Pair = pairing.View()
	}
	return status
}

// relayCommand serves the receiver-side operations. Only parsing and the two
// stateful helpers live here: the point itself is saved through the ordinary
// configuration path so the host keeps one editor and one revision source.
func relayCommand(request coreipc.Message, discovery *RelayDiscovery, pairing *RelayPairing) (any, error, bool) {
	switch request.Operation {
	case "relay.browse.start":
		if discovery == nil {
			return nil, &coreipc.Fault{Code: "unavailable", Detail: "发现组件不可用"}, false
		}
		if err := discovery.Start(); err != nil {
			return nil, &coreipc.Fault{Code: "browse_failed", Detail: err.Error()}, false
		}
		return relayStatus(discovery, pairing), nil, false
	case "relay.browse.stop":
		if discovery != nil {
			discovery.Stop()
		}
		return relayStatus(discovery, pairing), nil, false
	case "relay.pair.start":
		if pairing == nil {
			return nil, &coreipc.Fault{Code: "unavailable", Detail: "配对组件不可用"}, false
		}
		var input struct {
			Host    string `json:"host"`
			Port    int    `json:"port"`
			ShareID string `json:"shareId"`
			// Name is the share's public alias; Device is this phone's own name.
			// They travel separately: the alias names the resulting node, the
			// device name is what the host shows in its request list.
			Name   string `json:"name"`
			Device string `json:"device"`
			PIN    string `json:"pin"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, err, false
		}
		if len(input.Host) > 45 || len(input.ShareID) > 64 || len(input.Name) > lanname.MaxBytes || len(input.Device) > 64 || len(input.PIN) > 16 {
			return nil, coreipc.ErrProtocol, false
		}
		device := strings.TrimSpace(input.Device)
		if device == "" {
			device = "Android 设备"
		}
		if err := pairing.Start(relaycontract.PairTarget{Host: input.Host, Port: input.Port, ShareID: input.ShareID,
			Name: device, HostName: strings.TrimSpace(input.Name)}, input.PIN); err != nil {
			return nil, &coreipc.Fault{Code: "pair_rejected", Detail: err.Error()}, false
		}
		return relayStatus(discovery, pairing), nil, false
	case "relay.pair.cancel":
		if pairing != nil {
			pairing.Cancel()
		}
		return relayStatus(discovery, pairing), nil, false
	case "relay.pair.finish":
		if pairing == nil {
			return nil, &coreipc.Fault{Code: "unavailable", Detail: "配对组件不可用"}, false
		}
		imported, err := pairing.Finish()
		if err != nil {
			return nil, shareFault(err), false
		}
		return imported, nil, false
	case "relay.pair.ack":
		if pairing == nil {
			return nil, &coreipc.Fault{Code: "unavailable", Detail: "配对组件不可用"}, false
		}
		if err := pairing.Ack(); err != nil {
			return nil, shareFault(err), false
		}
		return relayStatus(discovery, pairing), nil, false
	case "relay.parse":
		var input struct {
			Code string `json:"code"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, err, false
		}
		imported, err := ParseRelayCode(input.Code)
		if err != nil {
			detail := err.Error()
			if len(detail) > coreipc.MaxDetail {
				detail = detail[:coreipc.MaxDetail]
			}
			return nil, &coreipc.Fault{Code: "invalid_code", Detail: detail}, false
		}
		return imported, nil, false
	default:
		return nil, &coreipc.Fault{Code: "unsupported"}, false
	}
}
