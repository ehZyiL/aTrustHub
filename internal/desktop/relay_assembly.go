package desktop

import (
	"context"
	"errors"
	"fmt"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/relay"
	relayadapter "github.com/ehzyil/connect-hub/internal/relay/adapter"
	relayclient "github.com/ehzyil/connect-hub/internal/relay/client"
	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	relayprocess "github.com/ehzyil/connect-hub/internal/relay/process"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/mythologyli/zju-connect/hublicense"
)

// setupLANShare is composition only. Pages retain the client interface.
func (a *app) setupLANShare() {
	executable := a.relayComponentPath()
	if executable == "" {
		a.lanShare = relayclient.Unavailable("缺少局域网分享组件 connect-hub-relay，请使用包含 core/connect-hub-relay 的完整安装包；基础 VPN 仍可使用")
	} else {
		controller := relay.NewController(
			store.RelayShareStore{Store: a.store}, relayadapter.SourceAdapter{
				Acquire: a.acquireRelaySource,
				Config:  a.configForBackground,
			}, lanAddresses{},
			func(format string, args ...any) {
				if a.bus != nil {
					a.bus.Add("app", fmt.Sprintf(format, args...))
				}
			}, a.lanShareChanged,
		)
		if err := controller.SetServerFactory(relayprocess.FactoryWithLicense(executable, a.relayLicenseSource())); err != nil {
			a.lanShare = relayclient.Unavailable(err.Error())
		} else {
			a.lanShare = relayclient.NewLocal(controller)
		}
	}
	a.relayCheck = func(ctx context.Context, code relay.ShareCode) ([]string, error) {
		var options relay.DiagnoseOptions
		if a.desktopAuth != nil {
			if hint := a.relayJoinLicenseHint(); hint != "" {
				return nil, errors.New(hint)
			}
			run := a.desktopAuth.live.Load()
			if run == nil || !a.desktopBusinessAllowed() {
				return nil, vpn.ErrWorkAuthorization
			}
			options.PeerLicense = &relay.PeerLicenseOptions{Trust: a.desktopAuth.config.Trust,
				Active: func() bool { return a.desktopFeatureAllowed("relay.join") },
				Sign: func(ctx context.Context, challenge hublicense.Challenge) (hublicense.Proof, error) {
					if err := ctx.Err(); err != nil {
						return hublicense.Proof{}, err
					}
					proof, _, err := run.SignComponent(challenge, "relay.join")
					return proof, err
				}}
		}
		return relay.FormatReport(relay.Diagnose(ctx, code, options)), nil
	}
	a.lanShareUI.results = make(chan lanShareResult, 4)
	a.pairStart = func(ctx context.Context, target relaycontract.PairTarget, pin string) (relaycontract.PairAttempt, error) {
		return relayprocess.StartPairingWithLicense(ctx, executable, target, pin, a.relayLicenseSource())
	}
	a.setupLANDiscovery()
}

func (a *app) relayConnector() vpn.Registration {
	return vpn.Registration{Protocol: model.ProtocolLANRelay, Connect: relayprocess.NewConnectorWithLicense(a.relayComponentPath(), a.saveRelaySnapshot, a.relayLicenseSource())}
}

func (a *app) relayLicenseSource() relayprocess.LicenseSource {
	if a.desktopAuth == nil {
		return nil
	}
	return a.desktopAuth.live.Load
}

// acquireRelaySource binds one access point for sharing. It must return an
// untyped nil when the manager refuses: the controller closes whatever it
// receives on the error path, and a typed nil *vpn.RelayShareSource would make
// that cleanup panic instead of waiting for the access point to connect.
func (a *app) acquireRelaySource(ctx context.Context, id string) (relay.Source, error) {
	if a.mgr == nil {
		return nil, relay.ErrPointNotReady
	}
	src, err := a.mgr.AcquireRelayShareSource(id)
	if err == nil && src == nil {
		err = relay.ErrPointNotReady
	}
	if err != nil {
		return nil, err
	}
	return src, nil
}

func (a *app) relayComponentPath() string {
	if a.relayExecutable != "" {
		return a.relayExecutable
	}
	return relayprocess.FindExecutable()
}
