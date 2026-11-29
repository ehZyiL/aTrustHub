package contract

import (
	"context"

	"github.com/ehzyil/connect-hub/internal/workeripc"
)

// DNSExchanger is optional; aTrust sessions retain their existing behavior.
// It only accepts internal DNS questions scoped to this EasyConnect session.
type DNSExchanger interface {
	ExchangeDNS(context.Context, []byte) ([]byte, error)
}

// MappedDNSExchanger is the optional system-capture DNS capability. A session
// that implements it rewrites A answers into the platform-assigned prefix and
// keeps the alias table needed to restore the original destination on dial.
type MappedDNSExchanger interface {
	ExchangeMappedDNS(context.Context, []byte, string) (workeripc.Message, error)
}
