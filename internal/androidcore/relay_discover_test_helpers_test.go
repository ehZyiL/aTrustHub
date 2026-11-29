package androidcore

import relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"

// relayPairTarget keeps the test fixtures readable without importing the
// contract everywhere.
type relayPairTarget struct {
	Host    string
	Port    int
	ShareID string
}

func (t relayPairTarget) pairTarget() relaycontract.PairTarget {
	return relaycontract.PairTarget{Host: t.Host, Port: t.Port, ShareID: t.ShareID, Name: "test"}
}
