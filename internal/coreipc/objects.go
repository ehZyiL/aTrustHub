package coreipc

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

type objectRecord struct {
	descriptor Object
	data       []byte
	next       int
	ready      bool
	expires    time.Time
}

// Objects bounds both outgoing snapshots and incoming opaque uploads. A new
// command must explicitly consume its upload; chunks alone publish no state.
type Objects struct {
	mu      sync.Mutex
	records map[string]*objectRecord
}

func NewObjects() *Objects { return &Objects{records: make(map[string]*objectRecord)} }
func (o *Objects) expire() {
	for id, record := range o.records {
		if time.Now().After(record.expires) {
			delete(o.records, id)
		}
	}
}

func (o *Objects) Offer(data []byte) (Object, error) {
	descriptor, err := DescribeObject(data)
	if err != nil {
		return Object{}, err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expire()
	if len(o.records) >= 2 {
		return Object{}, ErrBusy
	}
	o.records[descriptor.ID] = &objectRecord{descriptor: descriptor, data: append([]byte(nil), data...), ready: true, expires: time.Now().Add(30 * time.Second)}
	return descriptor, nil
}

func (o *Objects) Begin(descriptor Object) error {
	if err := descriptor.Validate(); err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expire()
	if len(o.records) >= 2 {
		return ErrBusy
	}
	if o.records[descriptor.ID] != nil {
		return ErrStale
	}
	o.records[descriptor.ID] = &objectRecord{descriptor: descriptor, data: make([]byte, 0, descriptor.Bytes), expires: time.Now().Add(30 * time.Second)}
	return nil
}

func (o *Objects) Put(chunk Chunk) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expire()
	record := o.records[chunk.ID]
	if record == nil {
		return ErrStale
	}
	if record.ready || chunk.Index != record.next || len(chunk.Data) != min(MaxChunkBytes, record.descriptor.Bytes-len(record.data)) {
		return ErrProtocol
	}
	record.data = append(record.data, chunk.Data...)
	record.next++
	if record.next == record.descriptor.Chunks {
		sum := sha256.Sum256(record.data)
		if hex.EncodeToString(sum[:]) != record.descriptor.SHA256 {
			delete(o.records, chunk.ID)
			return ErrProtocol
		}
		record.ready = true
	}
	return nil
}

func (o *Objects) Read(id string, index int) (Chunk, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expire()
	record := o.records[id]
	if record == nil {
		return Chunk{}, ErrStale
	}
	if !record.ready || index < 0 || index >= record.descriptor.Chunks {
		return Chunk{}, ErrProtocol
	}
	start := index * MaxChunkBytes
	return Chunk{ID: id, Index: index, Data: append([]byte(nil), record.data[start:min(start+MaxChunkBytes, len(record.data))]...)}, nil
}

func (o *Objects) Take(id string) ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expire()
	record := o.records[id]
	if record == nil {
		return nil, ErrStale
	}
	if !record.ready {
		return nil, ErrProtocol
	}
	delete(o.records, id)
	return append([]byte(nil), record.data...), nil
}

func (o *Objects) Drop(id string) { o.mu.Lock(); defer o.mu.Unlock(); delete(o.records, id) }
