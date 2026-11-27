package coreipc

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

type pendingRequest struct {
	operation string
	response  chan Message
	scope     Message
}

// Connection owns a single reader and writer. Start is explicit. Host responses
// are delivered by the reader, independently of the command consumer.
type Connection struct {
	input         io.ReadCloser
	output        io.WriteCloser
	instance, run string
	inbox, outbox *queue
	done          chan struct{}
	closeOnce     sync.Once
	startOnce     sync.Once
	wg            sync.WaitGroup
	sendMu        sync.Mutex
	sendSequence  uint64
	mu            sync.Mutex
	err           error
	pending       map[string]pendingRequest
	incoming      map[string]string
	late          map[string]string
	lateOrder     []string
	written       atomic.Uint64
	writePulse    chan struct{}
}

func NewConnection(input io.ReadCloser, output io.WriteCloser, instance, run string) (*Connection, error) {
	if input == nil || output == nil || !ValidID(instance) || !ValidID(run) {
		return nil, ErrProtocol
	}
	return &Connection{input: input, output: output, instance: instance, run: run, inbox: newQueue(), outbox: newQueue(), done: make(chan struct{}),
		pending: make(map[string]pendingRequest), incoming: make(map[string]string), late: make(map[string]string), writePulse: make(chan struct{}, 1)}, nil
}

func (c *Connection) Start(ctx context.Context) {
	c.startOnce.Do(func() {
		c.wg.Add(3)
		go func() { defer c.wg.Done(); c.read() }()
		go func() { defer c.wg.Done(); c.write() }()
		go func() {
			defer c.wg.Done()
			select {
			case <-ctx.Done():
				c.Close(ctx.Err())
			case <-c.done:
			}
		}()
	})
}

func (c *Connection) Done() <-chan struct{} { return c.done }
func (c *Connection) Err() error            { c.mu.Lock(); defer c.mu.Unlock(); return c.err }
func (c *Connection) Wait()                 { c.wg.Wait() }

func (c *Connection) Close(err error) {
	c.closeOnce.Do(func() {
		if err == nil {
			err = ErrClosed
		}
		c.mu.Lock()
		c.err = err
		c.mu.Unlock()
		close(c.done)
		_ = c.input.Close()
		_ = c.output.Close()
	})
}

func (c *Connection) Send(message Message) error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	select {
	case <-c.done:
		return ErrClosed
	default:
	}
	message.Version, message.InstanceID, message.RunID = Version, c.instance, c.run
	message.Sequence = c.sendSequence + 1
	if err := message.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(message)
	if err != nil || len(data)+1 > MaxMessage {
		return ErrProtocol
	}
	data = append(data, '\n')
	if err := c.outbox.push(queuedMessage{encoded: data, sequence: message.Sequence}); err != nil {
		c.Close(err)
		return err
	}
	c.sendSequence++
	return nil
}

func (c *Connection) Next(ctx context.Context) (Message, error) {
	item, err := c.inbox.pop(ctx, c.done)
	return item.message, err
}

// Flush waits only for messages already accepted by Send. It does not run a
// second writer or assume that enqueueing the stop result delivered it.
func (c *Connection) Flush(ctx context.Context) error {
	c.sendMu.Lock()
	target := c.sendSequence
	c.sendMu.Unlock()
	for c.written.Load() < target {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			return c.Err()
		case <-c.writePulse:
		}
	}
	return nil
}

func (c *Connection) Reply(request Message, payload any, fault *Fault) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	message := Message{Type: "response", Operation: request.Operation, RequestID: request.RequestID,
		PointID: request.PointID, AttemptID: request.AttemptID, Generation: request.Generation, Payload: data, Error: fault}
	if err := c.Send(message); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.incoming, request.RequestID)
	c.mu.Unlock()
	return nil
}

func (c *Connection) Request(ctx context.Context, message Message, payload any, response any) error {
	id, err := NewID()
	if err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	budget := time.Until(deadline).Milliseconds()
	if budget > 300000 {
		budget = 300000
	}
	if budget < 1 {
		return context.DeadlineExceeded
	}
	message.Type, message.RequestID, message.Payload, message.TimeoutMS = "request", id, data, int(budget)
	waiter := pendingRequest{operation: message.Operation, response: make(chan Message, 1), scope: message}
	c.mu.Lock()
	if len(c.pending) >= MaxPending {
		c.mu.Unlock()
		return ErrBusy
	}
	c.pending[id] = waiter
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		// Timed-out response IDs are retained in a bounded window. Unknown IDs
		// outside it fail the connection rather than being mistaken for replies.
		c.late[id] = message.Operation
		c.lateOrder = append(c.lateOrder, id)
		if len(c.lateOrder) > 128 {
			delete(c.late, c.lateOrder[0])
			c.lateOrder = c.lateOrder[1:]
		}
		c.mu.Unlock()
	}()
	if err := c.Send(message); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return c.Err()
	case reply := <-waiter.response:
		if reply.Error != nil {
			return reply.Error
		}
		if response == nil {
			return nil
		}
		return Decode(reply.Payload, response)
	}
}

func (c *Connection) read() {
	scanner := bufio.NewScanner(c.input)
	scanner.Buffer(make([]byte, 4096), MaxMessage)
	scanner.Split(splitLine)
	var sequence uint64
	for scanner.Scan() {
		data := scanner.Bytes()
		var message Message
		if len(data)+1 > MaxMessage || Decode(data, &message) != nil || message.Validate() != nil {
			c.Close(ErrProtocol)
			return
		}
		if message.InstanceID != c.instance || message.RunID != c.run || message.Sequence != sequence+1 {
			c.Close(ErrStale)
			return
		}
		sequence = message.Sequence
		if message.Type == "response" {
			c.mu.Lock()
			waiter, ok := c.pending[message.RequestID]
			late := c.late[message.RequestID]
			c.mu.Unlock()
			if !ok {
				if late == message.Operation {
					continue
				}
				c.Close(ErrStale)
				return
			}
			if waiter.operation != message.Operation || waiter.scope.PointID != message.PointID || waiter.scope.AttemptID != message.AttemptID || waiter.scope.Generation != message.Generation {
				c.Close(ErrStale)
				return
			}
			select {
			case waiter.response <- message:
			default:
				c.Close(ErrProtocol)
				return
			}
			continue
		}
		if message.Type == "request" {
			c.mu.Lock()
			_, duplicate := c.incoming[message.RequestID]
			full := len(c.incoming) >= MaxQueueMessages+4
			if !duplicate && !full {
				c.incoming[message.RequestID] = message.Operation
			}
			c.mu.Unlock()
			if duplicate {
				c.Close(ErrStale)
				return
			}
			if full {
				c.Close(ErrBusy)
				return
			}
		}
		if err := c.inbox.push(queuedMessage{message: message, encoded: append([]byte(nil), data...)}); err != nil {
			c.Close(err)
			return
		}
	}
	if err := scanner.Err(); err != nil {
		c.Close(ErrProtocol)
	} else {
		c.Close(io.EOF)
	}
}

func (c *Connection) write() {
	for {
		item, err := c.outbox.pop(context.Background(), c.done)
		if err != nil {
			return
		}
		if n, err := c.output.Write(item.encoded); err != nil || n != len(item.encoded) {
			c.Close(ErrClosed)
			return
		}
		c.written.Store(item.sequence)
		select {
		case c.writePulse <- struct{}{}:
		default:
		}
	}
}

func splitLine(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\n' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) != 0 {
		return 0, nil, io.ErrUnexpectedEOF
	}
	return 0, nil, nil
}
