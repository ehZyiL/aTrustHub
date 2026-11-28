package androidcore

import (
	"context"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

type gatewayMethod struct {
	Type   string `json:"type"`
	Domain string `json:"domain"`
	Name   string `json:"name"`
}

type gatewayInspection struct {
	Certificate *workeripc.CertificateInfo `json:"certificate,omitempty"`
	Methods     []gatewayMethod            `json:"methods,omitempty"`
}

// Inspection never receives credentials and does not grant certificate trust.
// The host binds confirmation to the draft endpoint that requested it.
func inspectGateway(ctx context.Context, message coreipc.Message, options ControlOptions) (gatewayInspection, error) {
	var request struct {
		Address  string `json:"address"`
		Protocol string `json:"protocol"`
		Kind     string `json:"kind"`
	}
	var result gatewayInspection
	if coreipc.Decode(message.Payload, &request) != nil || len(request.Address) > 2048 || !options.Network.UIDExcluded {
		return result, coreipc.ErrProtocol
	}
	server, port, err := model.ParseAccessAddress(request.Address)
	if err != nil {
		return result, coreipc.ErrProtocol
	}
	if request.Kind == "certificate" && request.Protocol == model.ProtocolEasyConnect {
		result.Certificate, err = vpn.ProbeGatewayCertificateWithWorker(ctx, options.Worker, server, port)
		return result, err
	}
	if request.Kind != "methods" || request.Protocol != model.ProtocolATrust {
		return result, coreipc.ErrProtocol
	}
	methods, err := vpn.DetectAuthMethodsWithUnderlay(ctx, model.AccessPoint{Server: server, Port: port, Protocol: model.ProtocolATrust}, UnderlayFactory(options.Network))
	if err != nil {
		return result, err
	}
	if len(methods) > 32 {
		return result, coreipc.ErrProtocol
	}
	for _, method := range methods {
		result.Methods = append(result.Methods, gatewayMethod{boundedResourceText(method.Type, 256), boundedResourceText(method.Domain, 1024), boundedResourceText(method.Name, 1024)})
	}
	return result, nil
}
