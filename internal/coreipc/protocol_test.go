package coreipc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestDecodeRejectsAmbiguousJSON(t *testing.T) {
	for _, input := range []string{
		`{"value":1,"value":2}`, `{"value":{"scope":1,"scope":2}}`,
		`{"value":1,"extra":2}`, `{"value":1} {"value":2}`,
		`{"value":` + strings.Repeat("[", 70) + `0` + strings.Repeat("]", 70) + `}`,
	} {
		t.Run(input[:min(40, len(input))], func(t *testing.T) {
			var target struct {
				Value any `json:"value"`
			}
			if err := Decode([]byte(input), &target); !errors.Is(err, ErrProtocol) {
				t.Fatalf("ambiguous input accepted: %v", err)
			}
		})
	}
}

func TestObjectsDoNotPublishPartialCorruptOrExpiredUploads(t *testing.T) {
	o := NewObjects()
	data := bytes.Repeat([]byte("a"), MaxChunkBytes+5)
	descriptor, err := DescribeObject(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Begin(descriptor); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Take(descriptor.ID); !errors.Is(err, ErrProtocol) {
		t.Fatal("partial upload published", err)
	}
	if err := o.Put(Chunk{ID: descriptor.ID, Index: 1, Data: data[:MaxChunkBytes]}); !errors.Is(err, ErrProtocol) {
		t.Fatal("out of order accepted", err)
	}
	if err := o.Put(Chunk{ID: descriptor.ID, Index: 0, Data: data[:MaxChunkBytes]}); err != nil {
		t.Fatal(err)
	}
	if err := o.Put(Chunk{ID: descriptor.ID, Index: 0, Data: data[:MaxChunkBytes]}); !errors.Is(err, ErrProtocol) {
		t.Fatal("duplicate accepted", err)
	}
	if err := o.Put(Chunk{ID: descriptor.ID, Index: 1, Data: []byte("bad!!")}); !errors.Is(err, ErrProtocol) {
		t.Fatal("corruption accepted", err)
	}
	if _, err := o.Take(descriptor.ID); !errors.Is(err, ErrStale) {
		t.Fatal("corrupt upload retained", err)
	}
	if err := o.Begin(descriptor); err != nil {
		t.Fatal(err)
	}
	o.records[descriptor.ID].expires = time.Now().Add(-time.Second)
	if _, err := o.Read(descriptor.ID, 0); !errors.Is(err, ErrStale) {
		t.Fatal("expired object readable", err)
	}
}

func TestQueueEnforcesCountAndBytesAndUnblocks(t *testing.T) {
	for _, size := range []int{1, MaxMessage} {
		q := newQueue()
		count := min(MaxQueueMessages, MaxQueueBytes/size)
		for range count {
			if err := q.push(queuedMessage{encoded: make([]byte, size)}); err != nil {
				t.Fatal(err)
			}
		}
		if err := q.push(queuedMessage{encoded: make([]byte, size)}); !errors.Is(err, ErrBusy) {
			t.Fatal("budget exceeded", err)
		}
		done := make(chan struct{})
		for range count {
			if _, err := q.pop(context.Background(), done); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := q.pop(ctx, done); !errors.Is(err, context.Canceled) {
			t.Fatal("cancel not observed", err)
		}
		close(done)
		if _, err := q.pop(context.Background(), done); !errors.Is(err, ErrClosed) {
			t.Fatal("close not observed", err)
		}
	}
}

func TestHostReplyDoesNotDependOnCommandConsumer(t *testing.T) {
	left, right := net.Pipe()
	core, _ := NewConnection(left, left, "instance", "run")
	host, _ := NewConnection(right, right, "instance", "run")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	core.Start(ctx)
	host.Start(ctx)
	defer func() { core.Close(nil); host.Close(nil); core.Wait(); host.Wait() }()
	served := make(chan error, 1)
	go func() {
		request, err := host.Next(ctx)
		if err == nil {
			err = host.Reply(request, map[string]string{"value": "opaque"}, nil)
		}
		served <- err
	}()
	// No goroutine calls core.Next. Its reader must deliver a host response.
	var result struct {
		Value string `json:"value"`
	}
	if err := core.Request(ctx, Message{Operation: "secret.get", PointID: "point", AttemptID: "attempt", Generation: 2}, map[string]string{}, &result); err != nil {
		t.Fatal(err)
	}
	if result.Value != "opaque" {
		t.Fatal("wrong result")
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

func TestConnectionRejectsReplay(t *testing.T) {
	left, right := net.Pipe()
	c, _ := NewConnection(left, left, "instance", "run")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c.Start(ctx)
	defer func() { c.Close(nil); right.Close(); c.Wait() }()
	message := Message{Version: Version, InstanceID: "instance", RunID: "run", Type: "event", Operation: "state.changed", Sequence: 1, Payload: json.RawMessage(`{}`)}
	first := make(chan struct{})
	go func() {
		encoder := json.NewEncoder(right)
		_ = encoder.Encode(message)
		<-first
		_ = encoder.Encode(message)
	}()
	if _, err := c.Next(ctx); err != nil {
		t.Fatal(err)
	}
	close(first)
	select {
	case <-c.Done():
	case <-ctx.Done():
		t.Fatal("replayed sequence did not terminate")
	}
	if !errors.Is(c.Err(), ErrStale) {
		t.Fatalf("reason %v", c.Err())
	}
}
