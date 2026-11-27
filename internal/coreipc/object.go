package coreipc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

// Object is a host-owned transfer capability, scoped to this IPC instance.
// Hosts allow at most two live objects and expire them after thirty seconds.
type Object struct {
	ID     string `json:"id"`
	Bytes  int    `json:"bytes"`
	Chunks int    `json:"chunks"`
	SHA256 string `json:"sha256"`
}

type Chunk struct {
	ID    string `json:"id"`
	Index int    `json:"index"`
	Data  []byte `json:"data"`
}

func DescribeObject(data []byte) (Object, error) {
	if len(data) == 0 || len(data) > MaxObjectBytes {
		return Object{}, ErrProtocol
	}
	id, err := NewID()
	if err != nil {
		return Object{}, err
	}
	sum := sha256.Sum256(data)
	return Object{ID: id, Bytes: len(data), Chunks: (len(data) + MaxChunkBytes - 1) / MaxChunkBytes, SHA256: hex.EncodeToString(sum[:])}, nil
}

func (o Object) Validate() error {
	sum, err := hex.DecodeString(o.SHA256)
	if !ValidID(o.ID) || o.Bytes < 1 || o.Bytes > MaxObjectBytes || o.Chunks < 1 || o.Chunks > MaxObjectChunks ||
		o.Chunks != (o.Bytes+MaxChunkBytes-1)/MaxChunkBytes || err != nil || len(sum) != sha256.Size {
		return ErrProtocol
	}
	return nil
}

func (c *Connection) ReadObject(ctx context.Context, scope Message, object Object) ([]byte, error) {
	if err := object.Validate(); err != nil {
		return nil, err
	}
	data := make([]byte, 0, object.Bytes)
	for index := 0; index < object.Chunks; index++ {
		scope.Operation = "object.read"
		var chunk Chunk
		if err := c.Request(ctx, scope, struct {
			ID    string `json:"id"`
			Index int    `json:"index"`
		}{object.ID, index}, &chunk); err != nil {
			return nil, err
		}
		want := min(MaxChunkBytes, object.Bytes-len(data))
		if chunk.ID != object.ID || chunk.Index != index || len(chunk.Data) != want {
			return nil, ErrProtocol
		}
		data = append(data, chunk.Data...)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != object.SHA256 {
		return nil, errors.New("object checksum mismatch")
	}
	return data, nil
}

// WriteObject sends chunks only after a purpose-specific begin operation has
// reserved this descriptor. A separate purpose-specific commit publishes it.
func (c *Connection) WriteObject(ctx context.Context, scope Message, object Object, data []byte) error {
	if err := object.Validate(); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if len(data) != object.Bytes || hex.EncodeToString(sum[:]) != object.SHA256 {
		return ErrProtocol
	}
	for index := 0; index < object.Chunks; index++ {
		start := index * MaxChunkBytes
		scope.Operation = "object.put"
		var ack struct {
			ID    string `json:"id"`
			Index int    `json:"index"`
		}
		if err := c.Request(ctx, scope, Chunk{ID: object.ID, Index: index, Data: data[start:min(start+MaxChunkBytes, len(data))]}, &ack); err != nil {
			return err
		}
		if ack.ID != object.ID || ack.Index != index {
			return ErrStale
		}
	}
	return nil
}
