// Package coreipc implements the private host/application control protocol.
// It is independent of the per-session Worker v7 protocol.
package coreipc

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

const (
	Version          = 1
	MaxMessage       = 64 << 10 // Includes the terminating newline.
	MaxDetail        = 4 << 10
	MaxQueueMessages = 32
	MaxQueueBytes    = 256 << 10
	MaxPending       = 32
	MaxChunkBytes    = 32 << 10
	MaxObjectBytes   = 2 << 20
	MaxObjectChunks  = 64
)

var (
	ErrProtocol     = errors.New("invalid core IPC message")
	ErrIncompatible = errors.New("incompatible core IPC version")
	ErrBusy         = errors.New("core IPC budget exhausted")
	ErrClosed       = errors.New("core IPC closed")
	ErrStale        = errors.New("stale core IPC identity")
)

type Fault struct {
	Code      string `json:"code"`
	Cause     string `json:"cause,omitempty"`
	Retryable bool   `json:"retryable"`
	Scope     string `json:"scope,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

func (f *Fault) Error() string { return f.Code }

type Message struct {
	Version         int             `json:"protocolVersion"`
	InstanceID      string          `json:"instanceId"`
	RunID           string          `json:"runId"`
	RequestID       string          `json:"requestId,omitempty"`
	Type            string          `json:"type"`
	Operation       string          `json:"operation"`
	Sequence        uint64          `json:"sequence"`
	TimeoutMS       int             `json:"timeoutMs,omitempty"`
	PointID         string          `json:"pointId,omitempty"`
	AttemptID       string          `json:"attemptId,omitempty"`
	Generation      int             `json:"gatewayGeneration,omitempty"`
	ResourceVersion string          `json:"resourceVersion,omitempty"`
	ConfigRevision  uint64          `json:"configRevision,omitempty"`
	NetworkEpoch    uint64          `json:"networkEpoch,omitempty"`
	TUNEpoch        uint64          `json:"tunEpoch,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
	Error           *Fault          `json:"error,omitempty"`
}

type Hello struct {
	Capabilities  []string `json:"capabilities"`
	WorkerVersion int      `json:"workerVersion"`
	WorkerSHA256  string   `json:"workerSha256"`
	MaxMessage    int      `json:"maxMessage"`
}

func NewID() (string, error) {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(data[:]), nil
}

func ValidID(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func validOperation(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z') && c != '.' && c != '_' {
			return false
		}
	}
	return true
}

func (m Message) Validate() error {
	if m.Version != Version {
		return ErrIncompatible
	}
	if !ValidID(m.InstanceID) || !ValidID(m.RunID) || m.Sequence == 0 || !validOperation(m.Operation) || m.TimeoutMS < 0 || m.TimeoutMS > 300000 {
		return ErrProtocol
	}
	switch m.Type {
	case "request", "response":
		if !ValidID(m.RequestID) {
			return ErrProtocol
		}
	case "event", "hello":
		if m.RequestID != "" {
			return ErrProtocol
		}
	default:
		return ErrProtocol
	}
	if (m.PointID != "" && !ValidID(m.PointID)) || (m.AttemptID != "" && !ValidID(m.AttemptID)) || m.Generation < 0 || len(m.ResourceVersion) > 128 {
		return ErrProtocol
	}
	if m.Error != nil && (m.Type != "response" || !ValidID(m.Error.Code) || len(m.Error.Detail) > MaxDetail || len(m.Error.Cause) > 128 || len(m.Error.Scope) > 128) {
		return ErrProtocol
	}
	return nil
}

func Decode(data []byte, target any) error {
	return decodeBounded(data, target, MaxMessage)
}

func DecodeObject(data []byte, target any) error {
	return decodeBounded(data, target, MaxObjectBytes)
}

func decodeBounded(data []byte, target any, limit int) error {
	if len(data) == 0 || len(data) > limit || !utf8.Valid(data) {
		return ErrProtocol
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := uniqueJSON(decoder, 0); err != nil {
		return ErrProtocol
	}
	if _, err := decoder.Token(); err != io.EOF {
		return ErrProtocol
	}
	decoder = json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return ErrProtocol
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return ErrProtocol
	}
	return nil
}

// Validate every nested object before json.Unmarshal can silently replace
// duplicate identity fields. Match the Android host's bounded JSON grammar.
func uniqueJSON(decoder *json.Decoder, depth int) error {
	if depth > 64 {
		return ErrProtocol
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, container := token.(json.Delim)
	if !container {
		return nil
	}
	switch delimiter {
	case '{':
		keys := make(map[string]bool)
		for decoder.More() {
			key, err := decoder.Token()
			name, valid := key.(string)
			if err != nil || !valid || keys[name] {
				return ErrProtocol
			}
			keys[name] = true
			if err := uniqueJSON(decoder, depth+1); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim('}') {
			return ErrProtocol
		}
	case '[':
		for decoder.More() {
			if err := uniqueJSON(decoder, depth+1); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim(']') {
			return ErrProtocol
		}
	default:
		return ErrProtocol
	}
	return nil
}
