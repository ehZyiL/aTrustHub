package androidcore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/relay/discovery"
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
	// Share identities persist in a private file; every other secret keeps the
	// host-mediated memory policy of the current core.
	secrets, err := OpenShareSecrets(options.Directory)
	if err != nil {
		return err
	}
	st, err := store.Open(options.Directory, secrets)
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
	// Android never restores a listener on its own: an enabled share becomes
	// paused before any controller exists. A failed write aborts the start
	// instead of restoring what the policy forbids.
	startupPaused, err := PrepareShareStartup(st)
	if err != nil {
		return err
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
	hello, _ := json.Marshal(coreipc.Hello{Capabilities: []string{"application_control", "config_revision", "session_host", "auth_host", "object_chunks", "state_poll", "resources_page", "vpn_ip_resources", "vpn_mapped_dns", "lan_share", "lan_relay", "user_library_v1", "business_events_v1"}, WorkerVersion: workeripc.Version, WorkerSHA256: options.WorkerSHA256, MaxMessage: coreipc.MaxMessage})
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
	// The relay connector is built before the manager exists; the callback is
	// late-bound so SaveSnapshot can seed the live protection gate.
	var liveManager atomic.Pointer[vpn.Manager]
	service, err := appcore.New(appcore.Options{Store: st, Credentials: host, RunID: options.RunID,
		Connector: vpn.NewProtocolConnectorWithWorker(vpn.ZJUOptions{UnderlayFactory: underlay, SessionStates: states, SessionRefreshInterval: 5 * time.Minute}, options.Worker,
			relayRegistration(st, func() *vpn.Manager { return liveManager.Load() })),
		Manager: vpn.ManagerOptions{UnderlayFactory: underlay, SessionStates: states}, RecoverTransient: true, PersistOnClose: true,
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
	liveManager.Store(manager)
	// Receiver history must be in place before any relay node can start.
	seedRelayHistory(st, manager)
	share, err := NewShareHost(work, options.RunID, st, manager, func(_ uint64, edit func(*model.Config) error) error {
		// The application service requires the current revision and applies the
		// configuration synchronously. Retry a concurrent commit instead of
		// leaving the share intent unsaved.
		for attempt := 0; attempt < 3; attempt++ {
			_, revision := st.ConfigSnapshot()
			_, err := service.Commit(revision, edit)
			if !errors.Is(err, store.ErrConfigConflict) {
				return err
			}
		}
		return store.ErrConfigConflict
	}, nil, nil)
	if err != nil {
		return err
	}
	share.StartupPaused(startupPaused)
	receiverDiscovery := NewRelayDiscovery(share.LANInterfaces, share.LocalShareID,
		discovery.NewMDNSBackend(func(format string, args ...any) {}), nil)
	receiverDiscovery.SetKnownShares(share.KnownRelayShares)
	receiverPairing := NewRelayPairing()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = share.Close(ctx)
		receiverDiscovery.Close()
		receiverPairing.Close()
	}()
	tunnel := NewTUNController(work, manager, options.Network, func() uint64 { _, revision := st.ConfigSnapshot(); return revision })
	defer tunnel.Close()
	objects := coreipc.NewObjects()
	backupRunnerState := newBackupRunner(st, options.Directory, deviceName())
	backupRunnerState.refresh()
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
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = share.Close(closeCtx)
			closeCancel()
			receiverDiscovery.Close()
			receiverPairing.Close()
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
			payload, operationErr, _ := controlCommand(operation, request, controlDeps{
				store: st, backup: backupRunnerState, service: service, authentication: authentication,
				objects: objects, tunnel: tunnel, share: share, discovery: receiverDiscovery,
				pairing: receiverPairing,
			}, options)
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
		detail := fault.Detail
		if len(detail) > coreipc.MaxDetail {
			detail = detail[:coreipc.MaxDetail]
		}
		return &coreipc.Fault{Code: fault.Code, Retryable: fault.Retryable, Detail: detail}
	}
	code := "operation_failed"
	switch {
	case errors.Is(err, library.ErrConflict), errors.Is(err, library.ErrInvalid), errors.Is(err, library.ErrVersion), errors.Is(err, library.ErrLimit), errors.Is(err, library.ErrNotFound), errors.Is(err, library.ErrDeleted):
		code = appcore.LibraryErrorCode(err)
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

// controlDeps is the set of components one command may reach. It travels as one
// value so adding a component does not rewrite every call site (and so a test
// can supply exactly what the command under test needs).
type controlDeps struct {
	store          *store.Store
	backup         *backupRunner
	service        *appcore.Service
	authentication *appcore.Authentication
	objects        *coreipc.Objects
	tunnel         *TUNController
	share          *ShareHost
	discovery      *RelayDiscovery
	pairing        *RelayPairing
}

func controlCommand(ctx context.Context, request coreipc.Message, deps controlDeps, options ...ControlOptions) (any, error, bool) {
	st, service, authentication, objects := deps.store, deps.service, deps.authentication, deps.objects
	tunnel, share, discovery, pairing := deps.tunnel, deps.share, deps.discovery, deps.pairing
	backupRunnerState := deps.backup
	if err := ctx.Err(); err != nil {
		return nil, err, false
	}
	switch request.Operation {
	case "access.page", "access.clear":
		payload, err := accessCommand(request, service.AccessEvents())
		return payload, err, false
	case "library.page", "library.mutate", "library.import_legacy", "library.retry":
		value, err := libraryCommand(request, service.Library(), objects)
		if err != nil {
			if errors.Is(err, coreipc.ErrProtocol) {
				return value, controlFault(err), false
			}
			return value, &coreipc.Fault{Code: appcore.LibraryErrorCode(err), Retryable: errors.Is(err, library.ErrConflict)}, false
		}
		return value, nil, false
	case "backup.configure", "backup.local", "backup.sync", "backup.preview",
		"backup.apply", "backup.cancel":
		value, err, _ := backupCommand(ctx, request, backupRunnerState)
		return value, err, false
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
		// Some host-side adapters (relay history) commit the store directly; the
		// poll is the synchronization point that lets the applied revision catch
		// up before the host plans a capture against it.
		service.SyncConfig()
		var backupView BackupSnapshot
		if backupRunnerState != nil {
			backupView = backupRunnerState.snapshot()
		}
		value, err := offered(objects, struct {
			appcore.Snapshot
			TUN    TUNStatus      `json:"tun"`
			Share  ShareStatus    `json:"share"`
			Relay  RelayStatus    `json:"relay"`
			Backup BackupSnapshot `json:"backup"`
		}{service.Snapshot(), tunnel.Snapshot(), share.Status(), relayStatus(discovery, pairing), backupView})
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
		previous := st.Config()
		preserveShareSettings(&cfg, st.Config())
		status, err := service.Commit(update.ExpectedRevision, func(current *model.Config) error { *current = cfg.Clone(); return nil })
		if err == nil {
			// Removing a relay node removes its attribution history too: a stale
			// cache for a node that no longer exists could otherwise keep a gate
			// closed for an address nobody shares any more. Best effort: the
			// configuration is already saved and must not be reported as failed.
			for _, point := range previous.Points {
				if point.Protocol == model.ProtocolLANRelay && cfg.Find(point.ID) == nil {
					_ = st.DeleteRelayKnown(point.ID)
				}
			}
		}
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
		if strings.HasPrefix(request.Operation, "share.") {
			return shareCommand(ctx, request, st, share)
		}
		if strings.HasPrefix(request.Operation, "relay.") {
			return relayCommand(request, discovery, pairing)
		}
		return nil, &coreipc.Fault{Code: "unsupported"}, false
	}
}

// preserveShareSettings keeps the share intent owned by share.*. A generic
// configuration edit may change access points and unrelated settings, never the
// share identity, switch state, bound address or discovery preference.
func preserveShareSettings(cfg *model.Config, current model.Config) {
	cfg.Settings.LANShare = current.Settings.LANShare
}

func validateMobileConfig(cfg model.Config) error {
	// The initial host is application control only; it must not activate desktop
	// listeners, launchers, relay services or saved automatic logins on startup.
	// LAN sharing is assembled by the Android core (host side only); the
	// desktop proxy, launcher, relay client types and automatic logins stay out.
	if cfg.Settings.AggregateEnabled || len(cfg.LocalApps) > 0 || cfg.Settings.TunEnabled || cfg.Settings.ProxyPassword != "" || cfg.Settings.AutoReconnect {
		return coreipc.ErrProtocol
	}
	if len(cfg.Points) > 64 {
		return coreipc.ErrProtocol
	}
	seen := make(map[string]bool)
	for _, point := range cfg.Points {
		if !coreipc.ValidID(point.ID) || seen[point.ID] || point.AutoConnect || point.SocksPort != 0 || len(point.Name) > 256 || len(point.Server) > 253 || len(point.Username) > 1024 {
			return coreipc.ErrProtocol
		}
		// LAN relay points are the receiver side of the same feature. Their
		// identity fields are validated by the model; a point without them can
		// never connect.
		if point.Protocol == model.ProtocolLANRelay && point.Relay == nil {
			return coreipc.ErrProtocol
		}
		seen[point.ID] = true
	}
	return nil
}
