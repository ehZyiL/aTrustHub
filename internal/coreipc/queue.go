package coreipc

import (
	"context"
	"sync"
)

type queuedMessage struct {
	message  Message
	encoded  []byte
	sequence uint64
}

// queue accounts bytes as well as count. wake is only a notification; callers
// always recheck under mu, so a notification may be coalesced safely.
type queue struct {
	mu    sync.Mutex
	items []queuedMessage
	bytes int
	wake  chan struct{}
}

func newQueue() *queue { return &queue{wake: make(chan struct{}, 1)} }

func (q *queue) push(item queuedMessage) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) >= MaxQueueMessages || q.bytes+len(item.encoded) > MaxQueueBytes {
		return ErrBusy
	}
	q.items = append(q.items, item)
	q.bytes += len(item.encoded)
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return nil
}

func (q *queue) pop(ctx context.Context, done <-chan struct{}) (queuedMessage, error) {
	for {
		if err := ctx.Err(); err != nil {
			return queuedMessage{}, err
		}
		select {
		case <-done:
			return queuedMessage{}, ErrClosed
		default:
		}
		q.mu.Lock()
		if len(q.items) > 0 {
			item := q.items[0]
			q.items[0] = queuedMessage{}
			q.items = q.items[1:]
			q.bytes -= len(item.encoded)
			q.mu.Unlock()
			return item, nil
		}
		q.mu.Unlock()
		select {
		case <-ctx.Done():
			return queuedMessage{}, ctx.Err()
		case <-done:
			return queuedMessage{}, ErrClosed
		case <-q.wake:
		}
	}
}
