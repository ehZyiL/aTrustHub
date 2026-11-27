package androidcore

import (
	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/routing"
)

type PreviewRequest struct {
	Network string `json:"network"`
	Address string `json:"address"`
}

// Preview uses Manager's pure policy APIs. It never resolves names or grants
// mapped identity. The result explains policy, not Android packet capture.
func previewRoute(service *appcore.Service, request PreviewRequest) (any, error) {
	if len(request.Address) > 512 || request.Network != "tcp" && request.Network != "udp" && request.Network != "dns" {
		return nil, coreipc.ErrProtocol
	}
	manager, err := service.Manager()
	if err != nil {
		return nil, err
	}
	var decision routing.Decision
	if request.Network == "dns" {
		if _, err := routing.NormalizeHost(request.Address); err != nil {
			return nil, coreipc.ErrProtocol
		}
		decision = manager.PreviewDNS(request.Address, "")
	} else {
		query := routing.Request{Network: request.Network, Address: request.Address, Entry: "Android 预览"}
		if _, _, _, err := routing.ParseRequest(query); err != nil {
			return nil, coreipc.ErrProtocol
		}
		decision = manager.PreviewRoute(query)
	}
	return struct {
		Action string   `json:"action"`
		Target string   `json:"target"`
		Reason string   `json:"reason"`
		Owners []string `json:"owners"`
		RuleID string   `json:"ruleId,omitempty"`
	}{decision.Action, decision.Target, decision.Reason, append([]string{}, decision.Owners...), decision.RuleID}, nil
}
