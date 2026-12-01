package androidcore

import (
	"github.com/ehzyil/connect-hub/internal/accesslog"
	"github.com/ehzyil/connect-hub/internal/coreipc"
)

func accessCommand(request coreipc.Message, events *accesslog.Store) (any, error) {
	switch request.Operation {
	case "access.page":
		var input accesslog.PageRequest
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, err
		}
		return events.Page(input)
	case "access.clear":
		var input struct {
			RunID      string `json:"runId"`
			ClearEpoch uint64 `json:"clearEpoch"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, err
		}
		return events.Clear(input.RunID, input.ClearEpoch)
	default:
		return nil, coreipc.ErrProtocol
	}
}
