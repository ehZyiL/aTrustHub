package androidcore

import (
	"context"
	"errors"
	"net"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/store"
)

// ShareReply is the bounded answer of every share operation. The token, the PIN
// and the certificate never enter it: only Code (from share.code) and Pair (from
// the explicit create) carry temporary values.
type ShareReply struct {
	Share    ShareStatus    `json:"share"`
	Revision uint64         `json:"revision"`
	Code     string         `json:"code,omitempty"`
	Pair     *SharePairView `json:"pair,omitempty"`
}

// shareFault maps a share failure to a stable wire code plus a bounded human
// message. Clients switch on the code; the detail is only for display.
func shareFault(err error) error {
	var fault *coreipc.Fault
	if errors.As(err, &fault) {
		return err
	}
	code := "operation_failed"
	switch {
	case errors.Is(err, coreipc.ErrStale):
		code = "stale"
	case errors.Is(err, coreipc.ErrProtocol), errors.Is(err, ErrShareCandidatesInvalid), errors.Is(err, store.ErrSecretScope):
		code = "invalid_request"
	case errors.Is(err, ErrShareLANUnavailable):
		code = "lan_unavailable"
	case errors.Is(err, ErrShareLANChanged):
		code = "lan_changed"
	case errors.Is(err, ErrShareResumeRequired):
		code = "resume_required"
	case errors.Is(err, ErrShareNotRetryable):
		code = "not_retryable"
	case errors.Is(err, ErrShareNotRunning):
		code = "not_running"
	case errors.Is(err, context.DeadlineExceeded):
		code = "timeout"
	case errors.Is(err, context.Canceled):
		code = "canceled"
	}
	detail := err.Error()
	if len(detail) > coreipc.MaxDetail {
		detail = detail[:coreipc.MaxDetail]
	}
	return &coreipc.Fault{Code: code, Retryable: code == "timeout", Detail: detail}
}

// shareCommand handles the share.* operations. Every input is bounded here, not
// only in the UI, and every reply carries the current snapshot and revision so
// the host never has to guess the new state.
func shareCommand(ctx context.Context, request coreipc.Message, st *store.Store, share *ShareHost) (any, error, bool) {
	revision := func() uint64 {
		_, value := st.ConfigSnapshot()
		return value
	}
	if share == nil {
		return nil, &coreipc.Fault{Code: "unavailable", Detail: "分享组件不可用"}, false
	}
	switch request.Operation {
	case "share.enable":
		var opts struct {
			PointID       string `json:"pointId"`
			InterfaceName string `json:"interfaceName"`
			PreferredIPv4 string `json:"preferredIpv4"`
			Port          int    `json:"port"`
			Discovery     bool   `json:"discovery"`
			DiscoveryName string `json:"discoveryName"`
		}
		if err := coreipc.Decode(request.Payload, &opts); err != nil {
			return nil, err, false
		}
		if len(opts.PointID) > 128 || len(opts.InterfaceName) > maxCandidateNameBytes || len(opts.PreferredIPv4) > 45 || len(opts.DiscoveryName) > 256 {
			return nil, coreipc.ErrProtocol, false
		}
		if opts.PreferredIPv4 != "" && net.ParseIP(opts.PreferredIPv4) == nil {
			return nil, coreipc.ErrProtocol, false
		}
		status, err := share.Enable(ctx, relaycontract.EnableOptions{
			PointID:       opts.PointID,
			InterfaceName: opts.InterfaceName,
			PreferredIPv4: opts.PreferredIPv4,
			Port:          opts.Port,
			Discovery:     opts.Discovery,
			DiscoveryName: opts.DiscoveryName,
		})
		if err != nil {
			return nil, shareFault(err), false
		}
		return ShareReply{Share: status, Revision: revision()}, nil, false
	case "share.pause":
		status, err := share.Pause(ctx)
		if err != nil {
			return nil, shareFault(err), false
		}
		return ShareReply{Share: status, Revision: revision()}, nil, false
	case "share.resume":
		status, err := share.Resume(ctx)
		if err != nil {
			return nil, shareFault(err), false
		}
		return ShareReply{Share: status, Revision: revision()}, nil, false
	case "share.disable":
		status, err := share.Disable(ctx)
		if err != nil {
			return nil, shareFault(err), false
		}
		return ShareReply{Share: status, Revision: revision()}, nil, false
	case "share.code":
		code, err := share.Code()
		if err != nil {
			return nil, &coreipc.Fault{Code: "not_running", Detail: err.Error()}, false
		}
		if len(code) > 2048 {
			return nil, coreipc.ErrProtocol, false
		}
		return ShareReply{Share: share.Status(), Revision: revision(), Code: code}, nil, false
	case "share.retry":
		status, err := share.Retry(ctx)
		if err != nil {
			return nil, shareFault(err), false
		}
		return ShareReply{Share: status, Revision: revision()}, nil, false
	case "share.discovery.update":
		var update struct {
			Enabled bool   `json:"enabled"`
			Name    string `json:"name"`
		}
		if err := coreipc.Decode(request.Payload, &update); err != nil {
			return nil, err, false
		}
		if len(update.Name) > 256 {
			return nil, coreipc.ErrProtocol, false
		}
		status, err := share.SetDiscovery(ctx, update.Enabled, update.Name)
		if err != nil {
			// The announcement is already withdrawn when the save failed; the
			// host shows the failure and offers the retry below.
			return nil, &coreipc.Fault{Code: "discovery_persist", Detail: err.Error()}, false
		}
		return ShareReply{Share: status, Revision: revision()}, nil, false
	case "share.discovery.retry":
		status, err := share.RetryDiscoveryPreference(ctx)
		if err != nil {
			return nil, &coreipc.Fault{Code: "discovery_persist", Detail: err.Error()}, false
		}
		return ShareReply{Share: status, Revision: revision()}, nil, false
	case "share.pair":
		var command struct {
			Operation string `json:"operation"`
			ID        string `json:"id"`
		}
		if err := coreipc.Decode(request.Payload, &command); err != nil {
			return nil, err, false
		}
		pair, err := share.Pair(ctx, command.Operation, command.ID)
		if err != nil {
			return nil, shareFault(err), false
		}
		if err := validatePairView(pair); err != nil {
			return nil, err, false
		}
		return ShareReply{Share: share.Status(), Revision: revision(), Pair: &pair}, nil, false
	case "share.candidates":
		var snapshot ShareCandidateSnapshot
		if err := coreipc.Decode(request.Payload, &snapshot); err != nil {
			return nil, err, false
		}
		status, err := share.Candidates(snapshot)
		if err != nil {
			return nil, shareFault(err), false
		}
		return ShareReply{Share: status, Revision: revision()}, nil, false
	default:
		return nil, &coreipc.Fault{Code: "unsupported"}, false
	}
}

// validatePairView bounds a pairing response before it is serialised. A list of
// 128 devices with 32-byte keys still fits one object, but nothing may exceed
// the policy limits.
func validatePairView(view SharePairView) error {
	if len(view.Requests) > relaycontract.MaxPairRequests || len(view.Devices) > relaycontract.MaxPairedDevices {
		return coreipc.ErrProtocol
	}
	for _, request := range view.Requests {
		if len(request.Name) > 256 || len(request.DeviceID) > 128 || len(request.Verification) > 128 ||
			len(request.Source) > 128 || !validPairState(request.State) {
			return coreipc.ErrProtocol
		}
	}
	for _, device := range view.Devices {
		if len(device.Name) > 256 || len(device.ID) > 128 || len(device.RequestID) > 128 {
			return coreipc.ErrProtocol
		}
	}
	if (view.Invitation != nil && view.Invitation.Capacity < 0) || len(view.PIN) > 64 {
		return coreipc.ErrProtocol
	}
	return nil
}

// validPairState mirrors the states the pairing state machine can produce.
func validPairState(state string) bool {
	switch state {
	case "pending", "approved", "claimed", "rejected", "expired", "":
		return true
	}
	return false
}
