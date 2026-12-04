package process

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/mythologyli/zju-connect/hublicense"
)

func (source *remoteSource) checkPeerSequence(ctx context.Context, claims hublicense.Claims) error {
	data, err := json.Marshal(claims)
	if err != nil {
		return err
	}
	resp, err := source.request(ctx, http.MethodPost, "/peer-sequence", bytes.NewReader(data), "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return hublicense.ErrLicense
	}
	return nil
}

func (b *broker) peerSequence(writer http.ResponseWriter, request *http.Request) {
	if !b.authorized(writer, request) {
		return
	}
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var claims hublicense.Claims
	reader := http.MaxBytesReader(writer, request.Body, hublicense.MaxTokenSize)
	if b.history == nil || json.NewDecoder(reader).Decode(&claims) != nil || b.history.Accept(claims) != nil {
		writer.WriteHeader(http.StatusForbidden)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}
