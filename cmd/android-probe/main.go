// android-probe exercises APK process hosting before the production core exists.
// It has no VPN credentials, login or desktop runtime dependencies.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/ehzyil/connect-hub/internal/androidcore"
	"io"
	"os"
	"runtime"
)

const maxMessage = 64 << 10

type message struct {
	Version   int                    `json:"version"`
	Instance  string                 `json:"instanceId"`
	Request   string                 `json:"requestId,omitempty"`
	Operation string                 `json:"operation"`
	GOOS      string                 `json:"goos,omitempty"`
	GOARCH    string                 `json:"goarch,omitempty"`
	Go        string                 `json:"go,omitempty"`
	Error     string                 `json:"error,omitempty"`
	FD        *androidcore.FDRequest `json:"fd,omitempty"`
}

func main() {
	if err := run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "android-probe:", err)
		os.Exit(1)
	}
}

func run(input io.Reader, output io.Writer) error {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	instance := hex.EncodeToString(id[:])
	encoder := json.NewEncoder(output)
	if err := encoder.Encode(message{Version: 1, Instance: instance, Operation: "hello", GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Go: runtime.Version()}); err != nil {
		return err
	}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), maxMessage)
	seen := make(map[string]bool)
	for scanner.Scan() {
		var request message
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			return fmt.Errorf("invalid control message")
		}
		if request.Version != 1 || request.Instance != instance || request.Request == "" || len(request.Request) > 64 || seen[request.Request] {
			return fmt.Errorf("invalid control identity")
		}
		if len(seen) >= 1024 {
			return fmt.Errorf("probe request budget exhausted")
		}
		seen[request.Request] = true
		response := message{Version: 1, Instance: instance, Request: request.Request, Operation: "completed"}
		switch request.Operation {
		case "ping", "status":
		case "tun":
			if request.FD == nil || request.FD.InstanceID != instance || request.FD.RequestID != request.Request {
				return fmt.Errorf("invalid descriptor command")
			}
			file, err := androidcore.ReceiveTUN(context.Background(), *request.FD)
			if err == nil {
				err = androidcore.ProbeTUN(file)
			}
			if err != nil {
				response.Operation, response.Error = "failed", "descriptor transfer or close probe failed"
			}
		case "stop":
			return encoder.Encode(response)
		default:
			response.Operation, response.Error = "failed", "unsupported probe operation"
		}
		if err := encoder.Encode(response); err != nil {
			return err
		}
	}
	return scanner.Err()
}
