package process

import (
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// A child that acknowledged nothing and never exits must not keep application
// shutdown waiting: the budget has to expire and shutdown has to return.
func TestDiscoveryShutdownIsBoundedWhenSidecarHangs(t *testing.T) {
	old := discoveryShutdownBudget
	discoveryShutdownBudget = 100 * time.Millisecond
	t.Cleanup(func() { discoveryShutdownBudget = old })

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })
	go func() { _, _ = io.Copy(io.Discard, reader) }()

	r := &DiscoveryRuntime{cmd: &exec.Cmd{}, stdin: writer, procDone: make(chan struct{}), pubClosed: true,
		acks: map[uint64]chan event{}}
	b := r.Browser()
	returned := make(chan error, 1)
	go func() { returned <- b.Shutdown() }()
	select {
	case err := <-returned:
		if err == nil {
			t.Fatal("hung shutdown reported success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not honour its budget")
	}
}
