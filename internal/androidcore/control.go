package androidcore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

type ControlOptions struct {
	Directory    string
	RunID        string
	Worker       vpn.WorkerOptions
	WorkerSHA256 string
	Network      NetworkPolicy
}

// RunControl hosts application commands only. Data-plane/TUN capabilities are
// deliberately absent from hello until their implementation is wired.
func RunControl(ctx context.Context, input io.ReadCloser, output io.WriteCloser, options ControlOptions) error {
	if !coreipc.ValidID(options.RunID) {
		return coreipc.ErrProtocol
	}
	if !filepath.IsAbs(options.Directory) {
		return coreipc.ErrProtocol
	}
	if runtime.GOOS == "android" {
		executable, err := os.Executable()
		if err != nil {
			return err
		}
		worker, err := filepath.EvalSymlinks(options.Worker.Path)
		if err != nil {
			return err
		}
		executable, err = filepath.EvalSymlinks(executable)
		if err != nil {
			return err
		}
		if filepath.Dir(worker) != filepath.Dir(executable) || filepath.Base(worker) != "libconnect_hub_worker.so" {
			return coreipc.ErrProtocol
		}
	}
	if err := vpn.CheckWorker(ctx, options.Worker, options.WorkerSHA256); err != nil {
		return err
	}
	_, configStatErr := os.Stat(filepath.Join(options.Directory, "config.json"))
	st, err := store.Open(options.Directory, store.NewMemorySecrets())
	if err != nil {
		return err
	}
	if errors.Is(configStatErr, os.ErrNotExist) {
		if _, _, err := st.Commit(0, func(cfg *model.Config) error {
			cfg.Settings.AggregateEnabled = false
			cfg.Settings.SimpleMode = false
			cfg.Settings.AutoReconnect = false
			cfg.Settings.AutoLoginOptIn = true
			cfg.Settings.HealthIntervalSec = 0
			cfg.Settings.CaptureMode = model.CaptureModeOff
			return nil
		}); err != nil {
			return err
		}
	} else if configStatErr != nil {
		return configStatErr
	}
	if err := validateMobileConfig(st.Config()); err != nil {
		return err
	}
	instance, err := coreipc.NewID()
	if err != nil {
		return err
	}
	connection, err := coreipc.NewConnection(input, output, instance, options.RunID)
	if err != nil {
		return err
	}
	connection.Start(ctx)
	defer func() { connection.Close(nil); connection.Wait() }()
	hello, _ := json.Marshal(coreipc.Hello{Capabilities: []string{"application_control", "config_revision", "session_host", "auth_host", "object_chunks", "state_poll", "resources_page", "vpn_ip_resources", "vpn_mapped_dns"}, WorkerVersion: workeripc.Version, WorkerSHA256: options.WorkerSHA256, MaxMessage: coreipc.MaxMessage})
	if err := connection.Send(coreipc.Message{Type: "hello", Operation: "hello", Payload: hello}); err != nil {
		return err
	}
	handshake, cancel := context.WithTimeout(ctx, 10*time.Second)
	first, err := connection.Next(handshake)
	cancel()
	if err != nil {
		return err
	}
	if first.Type != "request" || first.Operation != "hello" {
		return coreipc.ErrProtocol
	}
	var accepted struct {
		WorkerVersion int    `json:"workerVersion"`
		WorkerSHA256  string `json:"workerSha256"`
	}
	if coreipc.Decode(first.Payload, &accepted) != nil || accepted.WorkerVersion != workeripc.Version || accepted.WorkerSHA256 != options.WorkerSHA256 {
		return coreipc.ErrIncompatible
	}
	if err := connection.Reply(first, struct {
		State string `json:"state"`
	}{"ready"}, nil); err != nil {
		return err
	}
	host := NewHostStore(connection)
	work, cancelWork := context.WithCancel(ctx)
	defer cancelWork()
	defer host.Close()
	host.SessionKey = func(id string) (contract.SessionKey, bool) {
		cfg := st.Config()
		point := cfg.Find(id)
		if point == nil {
			return contract.SessionKey{}, false
		}
		return vpn.SessionKeyFor(*point), true
	}
	states := vpn.NewSessionStates(host)
	underlay := UnderlayFactory(options.Network)
	authentication := appcore.NewAuthentication(nil)
	service, err := appcore.New(appcore.Options{Store: st, Credentials: host,
		Connector: vpn.NewProtocolConnectorWithWorker(vpn.ZJUOptions{UnderlayFactory: underlay, SessionStates: states, SessionRefreshInterval: 5 * time.Minute}, options.Worker),
		Manager:   vpn.ManagerOptions{UnderlayFactory: underlay, SessionStates: states}, RecoverTransient: true, PersistOnClose: true,
		Authentication: func(_ model.AccessPoint, scope appcore.LoginScope) appcore.AuthenticationHost {
			return authentication.Host(scope)
		}, PendingAuthentication: authentication.Pending})
	if err != nil {
		return err
	}
	var commands sync.WaitGroup
	defer func() {
		cancelWork()
		host.Close()
		commands.Wait()
		cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = service.Close(cleanup)
	}()
	if err := service.Start(ctx); err != nil {
		return err
	}
	manager, err := service.Manager()
	if err != nil {
		return err
	}
	tunnel := NewTUNController(work, manager, options.Network, func() uint64 { _, revision := st.ConfigSnapshot(); return revision })
	defer tunnel.Close()
	objects := coreipc.NewObjects()
	slots := make(chan struct{}, 4)
	for {
		request, err := connection.Next(ctx)
		if err != nil {
			return err
		}
		if request.Type != "request" {
			return coreipc.ErrProtocol
		}
		budget := 15 * time.Second
		if request.TimeoutMS > 0 {
			budget = min(time.Duration(request.TimeoutMS)*time.Millisecond, 30*time.Second)
		}
		if request.Operation == "core.stop" {
			cancelWork()
			_ = tunnel.Close()
			cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			operationErr := service.Close(cleanup)
			cancel()
			host.Close()
			commands.Wait()
			if err := connection.Reply(request, nil, controlFault(operationErr)); err != nil {
				return err
			}
			flush, cancel := context.WithTimeout(context.Background(), time.Second)
			err := connection.Flush(flush)
			cancel()
			return err
		}
		select {
		case slots <- struct{}{}:
		default:
			if err := connection.Reply(request, nil, &coreipc.Fault{Code: "busy", Retryable: true}); err != nil {
				return err
			}
			continue
		}
		commands.Add(1)
		go func(request coreipc.Message, budget time.Duration) {
			defer commands.Done()
			defer func() { <-slots }()
			operation, cancel := context.WithTimeout(work, budget)
			defer cancel()
			payload, operationErr, _ := controlCommand(operation, request, st, service, authentication, objects, tunnel, options)
			if err := connection.Reply(request, payload, controlFault(operationErr)); err != nil {
				connection.Close(err)
			}
		}(request, budget)
	}
}

func controlFault(err error) *coreipc.Fault {
	if err == nil {
		return nil
	}
	var fault *coreipc.Fault
	if errors.As(err, &fault) {
		return &coreipc.Fault{Code: fault.Code, Retryable: fault.Retryable}
	}
	code := "operation_failed"
	switch {
	case errors.Is(err, coreipc.ErrBusy):
		code = "busy"
	case errors.Is(err, store.ErrConfigConflict):
		code = "conflict"
	case errors.Is(err, coreipc.ErrProtocol):
		code = "invalid_request"
	case errors.Is(err, coreipc.ErrStale), errors.Is(err, appcore.ErrAuthStale), errors.Is(err, contract.ErrSessionStale):
		code = "stale"
	case errors.Is(err, appcore.ErrPointNotFound):
		code = "not_found"
	case errors.Is(err, context.DeadlineExceeded):
		code = "timeout"
	case errors.Is(err, context.Canceled):
		code = "canceled"
	}
	return &coreipc.Fault{Code: code, Retryable: code == "busy" || code == "timeout"}
}

func offered(objects *coreipc.Objects, value any) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	object, err := objects.Offer(data)
	if err != nil {
		return nil, err
	}
	return struct {
		Object coreipc.Object `json:"object"`
	}{object}, nil
}

func controlCommand(ctx context.Context, request coreipc.Message, st *store.Store, service *appcore.Service, authentication *appcore.Authentication, objects *coreipc.Objects, tunnel *TUNController, options ...ControlOptions) (any, error, bool) {
	if err := ctx.Err(); err != nil {
		return nil, err, false
	}
	switch request.Operation {
	case "gateway.inspect":
		if len(options) != 1 {
			return nil, coreipc.ErrProtocol, false
		}
		value, err := inspectGateway(ctx, request, options[0])
		return value, err, false
	case "service.probe":
		status := service.Snapshot().Config
		if status.State != "applied" || request.ConfigRevision != status.DesiredRevision || request.ConfigRevision != status.AppliedRevision {
			return nil, coreipc.ErrStale, false
		}
		value, err := probeService(ctx, service, request)
		_, revision := st.ConfigSnapshot()
		if revision != request.ConfigRevision {
			return nil, coreipc.ErrStale, false
		}
		return value, err, false
	case "access.parse":
		var input struct {
			Address string `json:"address"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil || len(input.Address) > 2048 {
			return nil, coreipc.ErrProtocol, false
		}
		host, port, err := model.ParseAccessAddress(input.Address)
		if err != nil {
			return nil, coreipc.ErrProtocol, false
		}
		return struct {
			Server string `json:"server"`
			Port   int    `json:"port"`
		}{host, port}, nil, false
	case "route.preview":
		status := service.Snapshot().Config
		if status.State != "applied" || request.ConfigRevision != status.DesiredRevision || request.ConfigRevision != status.AppliedRevision {
			return nil, coreipc.ErrStale, false
		}
		var preview PreviewRequest
		if err := coreipc.Decode(request.Payload, &preview); err != nil {
			return nil, err, false
		}
		value, err := previewRoute(service, preview)
		return value, err, false
	case "snapshot.get":
		value, err := offered(objects, struct {
			appcore.Snapshot
			TUN TUNStatus `json:"tun"`
		}{service.Snapshot(), tunnel.Snapshot()})
		return value, err, false
	case "vpn.prepare":
		status := service.Snapshot().Config
		if status.State != "applied" || request.ConfigRevision == 0 || request.ConfigRevision != status.DesiredRevision || request.ConfigRevision != status.AppliedRevision {
			return nil, coreipc.ErrStale, false
		}
		var prepare PrepareTUN
		var upload struct {
			ObjectID string `json:"objectId"`
		}
		if err := coreipc.Decode(request.Payload, &upload); err != nil {
			return nil, err, false
		}
		data, err := objects.Take(upload.ObjectID)
		if err != nil {
			return nil, err, false
		}
		if err := coreipc.DecodeObject(data, &prepare); err != nil {
			return nil, err, false
		}
		plan, err := tunnel.Prepare(request.ConfigRevision, prepare)
		if err != nil {
			return nil, err, false
		}
		value, err := offered(objects, plan)
		if err != nil {
			_, _ = tunnel.Abort(AbortTUN{PlanID: plan.ID})
		}
		return value, err, false
	case "vpn.commit":
		var commit CommitTUN
		if err := coreipc.Decode(request.Payload, &commit); err != nil {
			return nil, err, false
		}
		_, revision := st.ConfigSnapshot()
		if revision != request.ConfigRevision {
			// The new interface may already exist. Abort with established=true
			// retains its guarded state while rejecting stale authorization.
			_, _ = tunnel.Abort(AbortTUN{PlanID: commit.PlanID, Established: true})
			return nil, coreipc.ErrStale, false
		}
		status, err := tunnel.Commit(ctx, request, commit)
		return status, err, false
	case "vpn.abort":
		var abort AbortTUN
		if err := coreipc.Decode(request.Payload, &abort); err != nil {
			return nil, err, false
		}
		status, err := tunnel.Abort(abort)
		return status, err, false
	case "config.get":
		cfg, revision := st.ConfigSnapshot()
		value, err := offered(objects, struct {
			Config   model.Config `json:"config"`
			Revision uint64       `json:"revision"`
		}{cfg, revision})
		return value, err, false
	case "resources.page":
		status := service.Snapshot().Config
		if status.State != "applied" || request.ConfigRevision != status.DesiredRevision || request.ConfigRevision != status.AppliedRevision {
			return nil, coreipc.ErrStale, false
		}
		var page ResourcePageRequest
		if err := coreipc.Decode(request.Payload, &page); err != nil {
			return nil, err, false
		}
		data, err := resourcePage(service, request, page)
		if err != nil {
			return nil, err, false
		}
		_, revision := st.ConfigSnapshot()
		if revision != request.ConfigRevision {
			return nil, coreipc.ErrStale, false
		}
		value, err := offered(objects, data)
		return value, err, false
	case "object.begin":
		var object coreipc.Object
		if err := coreipc.Decode(request.Payload, &object); err != nil {
			return nil, err, false
		}
		return struct {
			ID string `json:"id"`
		}{object.ID}, objects.Begin(object), false
	case "object.put":
		var chunk coreipc.Chunk
		if err := coreipc.Decode(request.Payload, &chunk); err != nil {
			return nil, err, false
		}
		return struct {
			ID    string `json:"id"`
			Index int    `json:"index"`
		}{chunk.ID, chunk.Index}, objects.Put(chunk), false
	case "object.read":
		var read struct {
			ID    string `json:"id"`
			Index int    `json:"index"`
		}
		if err := coreipc.Decode(request.Payload, &read); err != nil {
			return nil, err, false
		}
		chunk, err := objects.Read(read.ID, read.Index)
		return chunk, err, false
	case "object.release":
		var release struct {
			ID string `json:"id"`
		}
		if err := coreipc.Decode(request.Payload, &release); err != nil {
			return nil, err, false
		}
		objects.Drop(release.ID)
		return nil, nil, false
	case "config.update":
		var update struct {
			ObjectID         string `json:"objectId"`
			ExpectedRevision uint64 `json:"expectedRevision"`
		}
		if err := coreipc.Decode(request.Payload, &update); err != nil {
			return nil, err, false
		}
		data, err := objects.Take(update.ObjectID)
		if err != nil {
			return nil, err, false
		}
		var cfg model.Config
		if coreipc.DecodeObject(data, &cfg) != nil {
			return nil, coreipc.ErrProtocol, false
		}
		if request.ConfigRevision != update.ExpectedRevision {
			return nil, coreipc.ErrStale, false
		}
		if err := validateMobileConfig(cfg); err != nil {
			return nil, err, false
		}
		cfg.Normalize()
		if err := validateMobileConfig(cfg); err != nil {
			return nil, err, false
		}
		status, err := service.Commit(update.ExpectedRevision, func(current *model.Config) error { *current = cfg.Clone(); return nil })
		return status, err, false
	case "point.connect", "point.disconnect", "point.logout":
		if !coreipc.ValidID(request.PointID) {
			return nil, coreipc.ErrProtocol, false
		}
		op := map[string]string{"point.connect": "connect", "point.disconnect": "disconnect", "point.logout": "logout"}[request.Operation]
		err := service.PointCommandAt(op, request.PointID, request.Generation, request.ConfigRevision)
		state := "completed"
		if op == "connect" {
			state = "accepted"
		}
		return struct {
			State string `json:"state"`
		}{state}, err, false
	case "auth.get", "auth.answer", "auth.cancel":
		var answer struct {
			ID    string `json:"id"`
			Value string `json:"value,omitempty"`
		}
		if err := coreipc.Decode(request.Payload, &answer); err != nil {
			return nil, err, false
		}
		scope := appcore.LoginScope{PointID: request.PointID, AttemptID: request.AttemptID, Generation: request.Generation}
		if request.Operation == "auth.get" {
			details, err := authentication.Details(answer.ID, scope)
			if err != nil {
				return nil, err, false
			}
			var image *coreipc.Object
			if len(details.Image) > 0 {
				object, err := objects.Offer(details.Image)
				if err != nil {
					return nil, err, false
				}
				image = &object
			}
			return struct {
				Details appcore.AuthDetails `json:"details"`
				Image   *coreipc.Object     `json:"image,omitempty"`
			}{details, image}, nil, false
		}
		return nil, authentication.Answer(answer.ID, scope, answer.Value, request.Operation == "auth.cancel"), false
	default:
		return nil, &coreipc.Fault{Code: "unsupported"}, false
	}
}

func validateMobileConfig(cfg model.Config) error {
	// The initial host is application control only; it must not activate desktop
	// listeners, launchers, relay services or saved automatic logins on startup.
	if cfg.Settings.AggregateEnabled || cfg.Settings.LANShare.Enabled || len(cfg.LocalApps) > 0 || cfg.Settings.TunEnabled || cfg.Settings.ProxyPassword != "" || cfg.Settings.AutoReconnect {
		return coreipc.ErrProtocol
	}
	if len(cfg.Points) > 64 {
		return coreipc.ErrProtocol
	}
	seen := make(map[string]bool)
	for _, point := range cfg.Points {
		if !coreipc.ValidID(point.ID) || seen[point.ID] || point.AutoConnect || point.SocksPort != 0 || point.Protocol == model.ProtocolLANRelay || len(point.Name) > 256 || len(point.Server) > 253 || len(point.Username) > 1024 {
			return coreipc.ErrProtocol
		}
		seen[point.ID] = true
	}
	return nil
}
