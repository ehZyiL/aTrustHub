package process

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ehzyil/connect-hub/internal/license"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/relay"
	"github.com/ehzyil/connect-hub/internal/relay/ctxlock"
	"github.com/mythologyli/zju-connect/hublicense"
)

const relayLicenseBudget = 4 * time.Second

type LicenseSource func() *license.DesktopRun

func relayLicenseFeature(mode string) string {
	switch mode {
	case "share":
		return "relay.share"
	case "import", "pair":
		return "relay.join"
	case "discovery":
		return "desktop.use"
	default:
		return ""
	}
}

type relayLicenseHello struct {
	Version    string `json:"version"`
	Mode       string `json:"mode"`
	Work       string `json:"work"`
	InstanceID string `json:"instanceId"`
}

type relayLicenseWriter struct {
	io.WriteCloser
	mu ctxlock.Mutex
}

func (writer *relayLicenseWriter) Write(raw []byte) (int, error) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	return writer.WriteCloser.Write(raw)
}

func encodeRelayCommand(ctx context.Context, input io.Writer, value any) error {
	if writer, ok := input.(*relayLicenseWriter); ok {
		if err := writer.mu.LockContext(ctx); err != nil {
			return err
		}
		defer writer.mu.Unlock()
		input = writer.WriteCloser
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return json.NewEncoder(input).Encode(value)
}

type relayLicenseOutput struct {
	scanner *bufio.Scanner
	events  chan event
	pending []byte
	sign    func(event) error
}

func (output *relayLicenseOutput) Read(destination []byte) (int, error) {
	for len(output.pending) == 0 {
		if !output.scanner.Scan() {
			if err := output.scanner.Err(); err != nil {
				return 0, err
			}
			return 0, io.EOF
		}
		raw := output.scanner.Bytes()
		var header struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(raw, &header) == nil && (header.Kind == "license-challenge" || header.Kind == "license-ready" || header.Kind == "license-sign") {
			var result event
			if json.Unmarshal(raw, &result) != nil {
				return 0, hublicense.ErrLicense
			}
			if header.Kind == "license-sign" {
				if err := output.sign(result); err != nil {
					return 0, err
				}
				continue
			}
			select {
			case output.events <- result:
			default:
				return 0, hublicense.ErrLicense
			}
			continue
		}
		output.pending = append(raw[:len(raw):len(raw)], '\n')
	}
	count := copy(destination, output.pending)
	output.pending = output.pending[count:]
	return count, nil
}

func authorizeRelayProcess(ctx context.Context, source LicenseSource, mode string, cmd *exec.Cmd, stdin io.WriteCloser, stdout io.ReadCloser) (io.WriteCloser, io.Reader, func(<-chan struct{}), error) {
	if source == nil {
		return stdin, stdout, func(<-chan struct{}) {}, nil
	}
	feature, identity := relayLicenseFeature(mode), model.NewID()
	run := source()
	if run == nil || feature == "" {
		return nil, nil, nil, hublicense.ErrLicense
	}
	ctx, cancel := context.WithTimeout(ctx, relayLicenseBudget)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
	defer stop()
	writer := &relayLicenseWriter{WriteCloser: stdin}
	if err := encodeRelayCommand(ctx, writer, relayLicenseHello{Version: ProtocolVersion, Mode: "license", Work: mode, InstanceID: identity}); err != nil {
		return nil, nil, nil, err
	}
	scanner := bufio.NewScanner(stdout)
	maxFrame := 256 << 10
	if mode == "import" {
		maxFrame = maxImportEvent
	}
	scanner.Buffer(make([]byte, 1024), maxFrame)
	read := func() (event, error) {
		var result event
		if !scanner.Scan() || len(scanner.Bytes()) > 8<<10 || json.Unmarshal(scanner.Bytes(), &result) != nil {
			return event{}, hublicense.ErrLicense
		}
		return result, nil
	}
	grant := func(ctx context.Context, expected string, next func() (event, error)) (int64, error) {
		challenge, err := next()
		if err != nil || challenge.Kind != "license-challenge" || challenge.Challenge == nil ||
			challenge.Challenge.Component != "relay-"+mode || challenge.Challenge.Identity != identity || challenge.Challenge.Operation != expected {
			return 0, hublicense.ErrLicense
		}
		proof, sequence, err := run.SignComponent(*challenge.Challenge, feature)
		if err != nil {
			return 0, err
		}
		if err := encodeRelayCommand(ctx, writer, command{Operation: "license-grant", Proof: &proof}); err != nil {
			return 0, err
		}
		ready, err := next()
		if err != nil || ready.Kind != "license-ready" {
			return 0, hublicense.ErrLicense
		}
		return sequence, nil
	}
	sequence, err := grant(ctx, "start", read)
	if err != nil || ctx.Err() != nil {
		return nil, nil, nil, hublicense.ErrLicense
	}
	output := &relayLicenseOutput{scanner: scanner, events: make(chan event, 2), sign: func(request event) error {
		response := command{Operation: "license-signed", ID: request.ID}
		challenge := request.Challenge
		if request.ID != 0 && challenge != nil && challenge.Component == "relay-peer-"+feature &&
			validRelaySigningOperation(mode, challenge.Operation) {
			proof, _, err := run.SignComponent(*challenge, feature)
			if err == nil {
				response.Proof = &proof
			} else if licenseSignPaused(run.View().State) {
				response.LicensePaused = true
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), relayLicenseBudget)
		defer cancel()
		stop := context.AfterFunc(ctx, func() { _ = stdin.Close() })
		defer stop()
		return encodeRelayCommand(ctx, writer, response)
	}}
	watch := func(done <-chan struct{}) {
		go func() {
			err := run.WatchComponent(done, sequence, func(ctx context.Context) (int64, error) {
				stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
				defer stop()
				if err := encodeRelayCommand(ctx, writer, command{Operation: "license-begin"}); err != nil {
					return 0, err
				}
				return grant(ctx, "renew", func() (event, error) {
					select {
					case response := <-output.events:
						return response, nil
					case <-done:
						return event{}, io.EOF
					case <-ctx.Done():
						return event{}, ctx.Err()
					}
				})
			}, func(ctx context.Context) error {
				stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
				defer stop()
				return encodeRelayCommand(ctx, writer, command{Operation: "license-pause"})
			})
			if err != nil {
				_ = stdin.Close()
			}
		}()
	}
	return writer, output, watch, nil
}

// licenseSignPaused reports whether a failed peer proof means "no new work for
// now" rather than "this runtime is gone". Degraded keeps existing sessions until
// the licence expires; revoking is the same window while the run is torn down.
// Locked is excluded on purpose: the child is closed right after.
func licenseSignPaused(state license.DesktopRunState) bool {
	return state == license.DesktopRunDegraded || state == license.DesktopRunRevoking
}

func validRelaySigningOperation(mode, operation string) bool {
	switch mode {
	case "share":
		return operation == relay.PeerOperationAuthenticate
	case "import":
		return operation == relay.PeerOperationAuthenticate || operation == relay.PeerOperationSession
	case "pair":
		return operation == relay.PeerOperationAuthenticate || operation == relay.PeerOperationPair
	default:
		return false
	}
}

type relayChildCommand struct {
	value command
	err   error
}

type relayChildControl struct {
	ctx      context.Context
	guard    *hublicense.Guard
	trust    *hublicense.Trust
	commands chan relayChildCommand
	encoder  *json.Encoder
	writeMu  sync.Mutex
	proofMu  sync.Mutex
	proofs   map[uint64]chan command
	proofID  atomic.Uint64
	paused   atomic.Bool
}

func (control *relayChildControl) peerLicense() *relay.PeerLicenseOptions {
	if control.trust == nil {
		return nil
	}
	return &relay.PeerLicenseOptions{Trust: control.trust, Active: control.acceptsWork, Sign: control.signPeer}
}

func (control *relayChildControl) signPeer(ctx context.Context, challenge hublicense.Challenge) (hublicense.Proof, error) {
	if !control.acceptsWork() {
		if control.paused.Load() && control.ctx.Err() == nil {
			return hublicense.Proof{}, relay.ErrPeerLicensePaused
		}
		return hublicense.Proof{}, hublicense.ErrLicense
	}
	id := control.proofID.Add(1)
	result := make(chan command, 1)
	control.proofMu.Lock()
	if control.proofs == nil {
		control.proofs = make(map[uint64]chan command)
	}
	control.proofs[id] = result
	control.proofMu.Unlock()
	defer func() {
		control.proofMu.Lock()
		delete(control.proofs, id)
		control.proofMu.Unlock()
	}()
	if err := control.write(event{Kind: "license-sign", ID: id, Challenge: &challenge}); err != nil {
		return hublicense.Proof{}, err
	}
	select {
	case response := <-result:
		if control.ctx.Err() == nil {
			if response.LicensePaused || !control.acceptsWork() {
				return hublicense.Proof{}, relay.ErrPeerLicensePaused
			}
			if response.Proof != nil {
				return *response.Proof, nil
			}
		}
	case <-ctx.Done():
	case <-control.ctx.Done():
	}
	return hublicense.Proof{}, hublicense.ErrLicense
}

func (control *relayChildControl) write(result event) error {
	control.writeMu.Lock()
	defer control.writeMu.Unlock()
	return control.encoder.Encode(result)
}

func (control *relayChildControl) acceptsWork() bool {
	return control.ctx.Err() == nil && (control.guard == nil || control.guard.AcceptsNewWork())
}

func (control *relayChildControl) challenge() error {
	challenge, err := control.guard.Challenge()
	if err != nil {
		return err
	}
	return control.write(event{Kind: "license-challenge", Challenge: &challenge})
}

func (control *relayChildControl) grant(value command) error {
	if value.Operation != "license-grant" || value.Proof == nil || control.guard.Accept(*value.Proof) != nil {
		return hublicense.ErrLicense
	}
	return control.write(event{Kind: "license-ready"})
}

func (control *relayChildControl) authorize(scanner *bufio.Scanner, trust *hublicense.Trust) (string, error) {
	var hello relayLicenseHello
	if json.Unmarshal(scanner.Bytes(), &hello) != nil || hello.Version != ProtocolVersion || hello.Mode != "license" ||
		hello.InstanceID == "" || relayLicenseFeature(hello.Work) == "" {
		return "", hublicense.ErrLicense
	}
	control.guard = hublicense.NewGuard(trust, "relay-"+hello.Work, hello.InstanceID, relayLicenseFeature(hello.Work))
	if err := control.challenge(); err != nil {
		return "", err
	}
	var value command
	if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &value) != nil || control.grant(value) != nil {
		return "", hublicense.ErrLicense
	}
	return hello.Work, nil
}

func (control *relayChildControl) read(scanner *bufio.Scanner, mode string, cancel context.CancelFunc) {
	defer cancel()
	for scanner.Scan() {
		var value command
		err := json.Unmarshal(scanner.Bytes(), &value)
		if control.guard != nil && err == nil {
			switch value.Operation {
			case "license-signed":
				control.proofMu.Lock()
				result := control.proofs[value.ID]
				control.proofMu.Unlock()
				if result != nil {
					select {
					case result <- value:
					default:
					}
				}
				continue
			case "license-begin":
				if control.challenge() != nil {
					return
				}
				continue
			case "license-grant":
				if control.grant(value) != nil {
					return
				}
				control.paused.Store(false)
				continue
			case "license-pause":
				control.guard.Pause()
				control.paused.Store(true)
				if mode == "discovery" || mode == "pair" {
					return
				}
				continue
			}
		}
		select {
		case control.commands <- relayChildCommand{value: value, err: err}:
		case <-control.ctx.Done():
			return
		}
	}
}
