// Package androidfd transfers a TUN descriptor from the Android service to the
// core over a one-shot abstract Unix socket. It is a leaf package so the probe
// entry point can use it without linking the share implementation.
package androidfd

import (
	"context"
	"errors"
	"io"
	"os"
	"time"
)

// FDRequest binds a one-shot descriptor transfer to an authenticated command.
// Socket names use the Linux abstract namespace; the name is not a credential.
type FDRequest struct {
	Socket     string `json:"socket"`
	Token      string `json:"token"`
	InstanceID string `json:"instanceId"`
	RequestID  string `json:"requestId"`
	Epoch      uint64 `json:"epoch"`
	PlanHash   string `json:"planHash"`
}

// ReceiveTUN duplicates a descriptor owned by the service. The caller owns the
// returned file; closing it never transfers ownership of the service's copy.
func ReceiveTUN(ctx context.Context, request FDRequest) (*os.File, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return receiveTUN(ctx, request)
}

// ProbeTUN checks deadline support and that Close wakes a blocked Go reader.
// It consumes at most one test packet before the close probe.
func ProbeTUN(file *os.File) error {
	defer file.Close()
	if err := file.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		return err
	}
	packet := make([]byte, 65536)
	if _, err := file.Read(packet); err != nil && !os.IsTimeout(err) {
		return err
	}
	if err := file.SetReadDeadline(time.Time{}); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		for {
			if _, err := file.Read(packet); err != nil {
				done <- err
				return
			}
		}
	}()
	// Let an actual nonblocking read enter the runtime poller before closing.
	time.Sleep(20 * time.Millisecond)
	if err := file.Close(); err != nil {
		return err
	}
	select {
	case err := <-done:
		if errors.Is(err, os.ErrClosed) || errors.Is(err, io.EOF) {
			return nil
		}
		return err
	case <-time.After(time.Second):
		return errors.New("TUN Close did not wake its reader")
	}
}
