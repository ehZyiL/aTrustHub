package contract

import (
	"context"
	"net"

	"github.com/ehzyil/connect-hub/internal/model"
)

// Underlay is a session-owned physical network capability. Protocol clients
// borrow it; the connector closes it after startup failure or session shutdown.
type Underlay interface {
	DialContext(context.Context, string, string) (net.Conn, error)
	ExcludeIP(net.IP)
	Close() error
}

type UnderlayFactory func(context.Context, model.AccessPoint) (Underlay, error)
