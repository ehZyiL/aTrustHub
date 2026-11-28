//go:build linux && !android

package androidcore

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"golang.org/x/sys/unix"
)

// These tests exercise real SCM_RIGHTS rejection on the Linux host. They do
// not substitute for accepting and closing an Android VpnService TUN.
func TestReceiveTUNRejectsInvalidDeliveryAndClosesDuplicates(t *testing.T) {
	for _, scenario := range []string{"zero", "multiple", "wrong_token", "wrong_epoch", "wrong_plan", "not_tun"} {
		t.Run(scenario, func(t *testing.T) {
			id, err := coreipc.NewID()
			if err != nil {
				t.Fatal(err)
			}
			request := FDRequest{Socket: "connect-hub.fd." + id, Token: strings.Repeat("ab", 32), InstanceID: "instance", RequestID: "request", Epoch: 1, PlanHash: "plan"}
			server, err := net.ListenUnix("unix", &net.UnixAddr{Name: "@" + request.Socket, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			_ = server.SetDeadline(time.Now().Add(2 * time.Second))
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			pipe, err := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(reader.Fd()), 10))
			if err != nil {
				t.Fatal(err)
			}
			before := countFDTarget(t, pipe)
			sent := make(chan error, 1)
			go func() {
				conn, err := server.AcceptUnix()
				if err != nil {
					sent <- err
					return
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				if _, err := bufio.NewReader(conn).ReadBytes('\n'); err != nil {
					sent <- err
					return
				}
				header := request
				rights := []int{int(reader.Fd())}
				switch scenario {
				case "zero":
					rights = nil
				case "multiple":
					rights = append(rights, int(writer.Fd()))
				case "wrong_token":
					header.Token = strings.Repeat("cd", 32)
				case "wrong_epoch":
					header.Epoch++
				case "wrong_plan":
					header.PlanHash = "other"
				}
				data, _ := json.Marshal(header)
				var ancillary []byte
				if len(rights) > 0 {
					ancillary = unix.UnixRights(rights...)
				}
				_, _, err = conn.WriteMsgUnix(append(data, '\n'), ancillary, nil)
				sent <- err
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			file, err := ReceiveTUN(ctx, request)
			if file != nil {
				file.Close()
				t.Fatal("invalid TUN accepted")
			}
			if err == nil {
				t.Fatal("missing delivery error")
			}
			if err := <-sent; err != nil {
				t.Fatal(err)
			}
			if after := countFDTarget(t, pipe); after != before {
				t.Fatalf("received descriptors leaked: before=%d after=%d", before, after)
			}
			if _, err := writer.Write([]byte{42}); err != nil {
				t.Fatal("sender's original descriptor was closed", err)
			}
		})
	}
}

func TestReceiveTUNCancellationWakesPendingRead(t *testing.T) {
	id, _ := coreipc.NewID()
	request := FDRequest{Socket: "connect-hub.fd." + id, Token: strings.Repeat("ab", 32), InstanceID: "instance", RequestID: "request", Epoch: 1, PlanHash: "plan"}
	server, err := net.ListenUnix("unix", &net.UnixAddr{Name: "@" + request.Socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	_ = server.SetDeadline(time.Now().Add(2 * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	accepted := make(chan error, 1)
	release := make(chan struct{})
	defer close(release)
	go func() {
		conn, err := server.AcceptUnix()
		if err != nil {
			accepted <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		_, err = bufio.NewReader(conn).ReadBytes('\n')
		accepted <- err
		cancel()
		<-release
	}()
	done := make(chan error, 1)
	go func() { _, err := ReceiveTUN(ctx, request); done <- err }()
	if err := <-accepted; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("unexpected cancellation result: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not wake descriptor receive")
	}
}

func countFDTarget(t *testing.T, target string) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		name, err := os.Readlink("/proc/self/fd/" + entry.Name())
		if err == nil && name == target {
			count++
		}
	}
	return count
}
