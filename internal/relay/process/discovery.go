package process

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ehzyil/connect-hub/internal/relay/ctxlock"
	"github.com/ehzyil/connect-hub/internal/relay/discovery"
	discoverycontract "github.com/ehzyil/connect-hub/internal/relay/discovery/contract"
)

// DiscoveryRuntime shares one short-lived relay process between announcement
// and browsing work. Constructing it opens no sockets and starts no process.
type DiscoveryRuntime struct {
	mu           sync.Mutex
	writeMu      ctxlock.Mutex
	executable   string
	license      LicenseSource
	verified     bool
	logf         func(string, ...any)
	onChange     func(discoverycontract.Status)
	emit         func(discoverycontract.Snapshot)
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	ready        chan struct{}
	readyErr     error
	starting     *discoveryLaunch
	procDone     chan struct{}
	procErr      error
	retiring     bool
	acks         map[uint64]chan event
	status       discoverycontract.Status
	snapshot     discoverycontract.Snapshot
	browseErr    string
	browseLive   bool
	pubClosed    bool
	browseClosed bool
	seq          atomic.Uint64
}

type discoveryLaunch struct {
	done   chan struct{}
	cancel context.CancelFunc
	err    error
}

var errDiscoveryStopped = errors.New("发现组件已退出，请重新开启发现")

func NewDiscoveryRuntime(executable string, logf func(string, ...any), onChange func(discoverycontract.Status), emit func(discoverycontract.Snapshot)) *DiscoveryRuntime {
	return NewDiscoveryRuntimeWithLicense(executable, logf, onChange, emit, nil)
}

func NewDiscoveryRuntimeWithLicense(executable string, logf func(string, ...any), onChange func(discoverycontract.Status), emit func(discoverycontract.Snapshot), source LicenseSource) *DiscoveryRuntime {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &DiscoveryRuntime{executable: executable, logf: logf, onChange: onChange, emit: emit, license: source,
		acks: make(map[uint64]chan event), status: discoverycontract.Status{State: discoverycontract.StatusIdle}}
}

type DiscoveryPublisher struct {
	runtime *DiscoveryRuntime
}

type DiscoveryBrowser struct {
	runtime *DiscoveryRuntime
}

func (r *DiscoveryRuntime) Publisher() *DiscoveryPublisher { return &DiscoveryPublisher{runtime: r} }
func (r *DiscoveryRuntime) Browser() *DiscoveryBrowser     { return &DiscoveryBrowser{runtime: r} }

func (p *DiscoveryPublisher) Set(a discoverycontract.Announcement) {
	if err := p.runtime.send(command{Operation: "publish-set", Announcement: &a}, false); err != nil {
		p.runtime.setStatus(discoverycontract.Status{State: discoverycontract.StatusFailed, Message: err.Error(), Generation: a.Generation})
	}
}

func (p *DiscoveryPublisher) Clear() {
	_ = p.runtime.sendIfRunning(command{Operation: "publish-clear"}, false)
}

func (p *DiscoveryPublisher) Status() discoverycontract.Status {
	p.runtime.mu.Lock()
	defer p.runtime.mu.Unlock()
	return p.runtime.status
}

func (p *DiscoveryPublisher) Close(ctx context.Context) error {
	_ = p.runtime.sendIfRunning(command{Operation: "publish-clear"}, false)
	p.runtime.mu.Lock()
	p.runtime.pubClosed = true
	closeNow := p.runtime.browseClosed
	p.runtime.mu.Unlock()
	if closeNow {
		return p.runtime.shutdown(ctx)
	}
	return nil
}

func (b *DiscoveryBrowser) Start(ifaces []discoverycontract.Interface) error {
	b.runtime.mu.Lock()
	if b.runtime.browseClosed {
		b.runtime.mu.Unlock()
		return errors.New("发现浏览器已退出")
	}
	b.runtime.browseLive = true
	b.runtime.mu.Unlock()
	err := b.runtime.send(command{Operation: "browse-start", Interfaces: append([]discoverycontract.Interface(nil), ifaces...)}, true)
	if err != nil {
		b.runtime.mu.Lock()
		b.runtime.browseLive = false
		b.runtime.browseErr = err.Error()
		b.runtime.mu.Unlock()
	}
	return err
}

func (b *DiscoveryBrowser) Refresh() error {
	return b.runtime.sendRunning(command{Operation: "browse-refresh"}, true)
}

func (b *DiscoveryBrowser) Snapshot() discoverycontract.Snapshot {
	b.runtime.mu.Lock()
	defer b.runtime.mu.Unlock()
	s := b.runtime.snapshot
	s.Candidates = append([]discoverycontract.Candidate(nil), s.Candidates...)
	return s
}

func (b *DiscoveryBrowser) Err() string {
	b.runtime.mu.Lock()
	defer b.runtime.mu.Unlock()
	return b.runtime.browseErr
}

func (b *DiscoveryBrowser) Close() error {
	b.runtime.mu.Lock()
	b.runtime.browseLive = false
	b.runtime.mu.Unlock()
	return b.runtime.sendIfRunning(command{Operation: "browse-close"}, true)
}

// discoveryShutdownBudget bounds the last-resort sidecar shutdown during app
// exit. It is a variable so tests can shorten it.
var discoveryShutdownBudget = 5 * time.Second

func (b *DiscoveryBrowser) Shutdown() error {
	b.runtime.mu.Lock()
	b.runtime.browseLive = false
	b.runtime.browseClosed = true
	closeNow := b.runtime.pubClosed
	b.runtime.mu.Unlock()
	if closeNow {
		// A wedged sidecar must not hang application exit: shutdown kills the
		// child when the budget expires.
		ctx, cancel := context.WithTimeout(context.Background(), discoveryShutdownBudget)
		defer cancel()
		return b.runtime.shutdown(ctx)
	}
	return b.runtime.sendIfRunning(command{Operation: "browse-close"}, true)
}

func (r *DiscoveryRuntime) setStatus(status discoverycontract.Status) {
	r.mu.Lock()
	r.status = status
	callback := r.onChange
	r.mu.Unlock()
	if callback != nil {
		callback(status)
	}
}

func (r *DiscoveryRuntime) ensure(ctx context.Context) error {
	for {
		r.mu.Lock()
		if r.pubClosed && r.browseClosed {
			r.mu.Unlock()
			return errDiscoveryStopped
		}
		launch := r.starting
		if launch == nil && r.cmd != nil && !r.retiring {
			r.mu.Unlock()
			return nil
		}
		if launch == nil && r.procDone != nil {
			done := r.procDone
			select {
			case <-done:
			default:
				r.mu.Unlock()
				select {
				case <-done:
					continue
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		if launch == nil {
			launchCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			launch = &discoveryLaunch{done: make(chan struct{}), cancel: cancel}
			r.starting = launch
			go r.start(launchCtx, launch)
		}
		r.mu.Unlock()
		select {
		case <-launch.done:
			return launch.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (r *DiscoveryRuntime) start(ctx context.Context, launch *discoveryLaunch) {
	err := r.launch(ctx)
	launch.cancel()
	r.mu.Lock()
	launch.err, r.starting = err, nil
	close(launch.done)
	r.mu.Unlock()
}

func (r *DiscoveryRuntime) launch(ctx context.Context) error {
	if r.executable == "" {
		return errors.New("缺少局域网发现组件 connect-hub-relay")
	}
	if !r.verified {
		probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		out, err := newCommandContext(probeCtx, r.executable, "--protocol-version").Output()
		cancel()
		if err != nil || strings.TrimSpace(string(out)) != ProtocolVersion {
			return errors.New("局域网发现组件版本不兼容，请重新安装完整程序")
		}
		r.verified = true
	}
	cmd := newCommand(r.executable)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return fmt.Errorf("局域网发现组件无法启动：%w", err)
	}
	stopStartup := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
	defer stopStartup()
	input, output, watchLicense, err := authorizeRelayProcess(ctx, r.license, "discovery", cmd, stdin, stdout)
	if err == nil {
		err = encodeRelayCommand(ctx, input, startup{Version: ProtocolVersion, Mode: "discovery"})
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	ready, done := make(chan struct{}), make(chan struct{})
	r.mu.Lock()
	r.cmd, r.stdin, r.ready, r.readyErr, r.retiring = cmd, input, ready, nil, false
	r.procDone, r.procErr = done, nil
	r.mu.Unlock()
	watchLicense(done)
	go r.watchProcess(cmd, output, ready, done)
	select {
	case <-ready:
		if !stopStartup() {
			return ctx.Err()
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.readyErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *DiscoveryRuntime) watchProcess(cmd *exec.Cmd, output io.Reader, ready, done chan struct{}) {
	r.readEvents(output, ready)
	waitErr := cmd.Wait()
	r.mu.Lock()
	r.cmd, r.stdin, r.procErr, r.retiring = nil, nil, waitErr, false
	select {
	case <-ready:
	default:
		r.readyErr = errors.Join(errDiscoveryStopped, waitErr)
		close(ready)
	}
	if r.browseLive && !r.browseClosed {
		r.browseErr = errDiscoveryStopped.Error()
		if waitErr != nil {
			r.browseErr = fmt.Sprintf("发现组件退出异常：%v", waitErr)
		}
	}
	r.browseLive = false
	cleared := len(r.snapshot.Candidates) != 0
	r.snapshot.Candidates = nil
	snapshot, emit := r.snapshot, r.emit
	status := discoverycontract.Status{State: discoverycontract.StatusIdle, Generation: r.status.Generation}
	statusChanged := r.status.State != discoverycontract.StatusIdle
	r.status = status
	onChange := r.onChange
	r.mu.Unlock()
	if cleared && emit != nil {
		emit(snapshot)
	}
	if statusChanged && onChange != nil {
		onChange(status)
	}
	close(done)
}

func (r *DiscoveryRuntime) readEvents(reader io.Reader, ready chan struct{}) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 256<<10)
	for scanner.Scan() {
		var e event
		if json.Unmarshal(scanner.Bytes(), &e) != nil {
			continue
		}
		if e.Kind == "ready" {
			r.mu.Lock()
			r.readyErr = nil
			select {
			case <-ready:
			default:
				close(ready)
			}
			r.mu.Unlock()
			continue
		}
		r.mu.Lock()
		if e.ID != 0 {
			if ack := r.acks[e.ID]; ack != nil {
				select {
				case ack <- e:
				default:
				}
			}
		}
		statusCallback, snapshotCallback := r.onChange, r.emit
		if e.Status != nil {
			r.status = *e.Status
		}
		if e.Snapshot != nil {
			r.snapshot = *e.Snapshot
			r.snapshot.Candidates = append([]discoverycontract.Candidate(nil), e.Snapshot.Candidates...)
			r.browseErr = ""
		}
		if e.Kind == "browse-error" {
			r.browseErr = e.Error
		}
		if e.Kind == "idle" {
			r.browseLive = false
			r.retiring = true
		}
		r.mu.Unlock()
		if e.Kind == "log" && e.Error != "" {
			r.logf("%s", e.Error)
		}
		if e.Status != nil && statusCallback != nil {
			statusCallback(*e.Status)
		}
		if e.Snapshot != nil && snapshotCallback != nil {
			snapshotCallback(*e.Snapshot)
		}
	}
}

func (r *DiscoveryRuntime) send(c command, waitAck bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := r.ensure(ctx); err != nil {
		return err
	}
	return r.sendCurrent(ctx, c, waitAck)
}

func (r *DiscoveryRuntime) sendIfRunning(c command, waitAck bool) error {
	err := r.sendRunning(c, waitAck)
	if errors.Is(err, errDiscoveryStopped) {
		return nil
	}
	return err
}

func (r *DiscoveryRuntime) sendRunning(c command, waitAck bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return r.sendCurrent(ctx, c, waitAck)
}

func (r *DiscoveryRuntime) sendCurrent(ctx context.Context, c command, waitAck bool) error {
	r.mu.Lock()
	ready, done, running := r.ready, r.procDone, r.cmd != nil && !r.retiring
	r.mu.Unlock()
	if !running {
		return errDiscoveryStopped
	}
	return r.sendExisting(ctx, c, ready, done, waitAck)
}

func (r *DiscoveryRuntime) sendExisting(ctx context.Context, c command, ready, done <-chan struct{}, waitAck bool) error {
	if ready != nil {
		select {
		case <-ready:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var ack chan event
	if waitAck {
		c.ID = r.seq.Add(1)
		ack = make(chan event, 1)
		r.mu.Lock()
		r.acks[c.ID] = ack
		r.mu.Unlock()
		defer func() { r.mu.Lock(); delete(r.acks, c.ID); r.mu.Unlock() }()
	}
	if err := r.writeMu.LockContext(ctx); err != nil {
		return err
	}
	r.mu.Lock()
	stdin := r.stdin
	current := r.procDone == done && !r.retiring
	r.mu.Unlock()
	if stdin == nil || !current {
		r.writeMu.Unlock()
		return errDiscoveryStopped
	}
	stop := context.AfterFunc(ctx, func() { _ = stdin.Close() })
	err := encodeRelayCommand(ctx, stdin, c)
	stop()
	r.writeMu.Unlock()
	if err != nil {
		return err
	}
	if ack == nil {
		return nil
	}
	select {
	case result := <-ack:
		if result.Error != "" {
			return errors.New(result.Error)
		}
		return nil
	case <-done:
		select {
		case result := <-ack:
			if result.Error != "" {
				return errors.New(result.Error)
			}
			return nil
		default:
			return errDiscoveryStopped
		}
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *DiscoveryRuntime) shutdown(ctx context.Context) error {
	r.mu.Lock()
	launch := r.starting
	r.mu.Unlock()
	if launch != nil {
		launch.cancel()
		select {
		case <-launch.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	running := r.cmd != nil && !r.retiring
	ready, done := r.ready, r.procDone
	r.mu.Unlock()
	if done == nil {
		return nil
	}
	var err error
	if running {
		err = r.sendExisting(ctx, command{Operation: "shutdown"}, ready, done, true)
	}
	select {
	case <-done:
		r.mu.Lock()
		waitErr := r.procErr
		r.mu.Unlock()
		if running && err == nil && waitErr != nil {
			err = waitErr
		}
	case <-ctx.Done():
		r.mu.Lock()
		cmd := r.cmd
		r.mu.Unlock()
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return errors.Join(err, ctx.Err())
	}
	return err
}

func runDiscoveryChild(control *relayChildControl) error {
	write := control.write
	logf := func(format string, args ...any) { _ = write(event{Kind: "log", Error: fmt.Sprintf(format, args...)}) }
	backend := discovery.NewMDNSBackend(logf)
	pub := discovery.NewPublisher(discovery.PublisherOptions{Backend: backend, Logf: logf,
		OnChange: func(status discoverycontract.Status) { _ = write(event{Kind: "status", Status: &status}) }})
	browser := discovery.NewBrowser(discovery.BrowserOptions{Backend: backend, Logf: logf,
		Emit: func(snapshot discoverycontract.Snapshot) {
			_ = write(event{Kind: "browse-snapshot", Snapshot: &snapshot})
		}})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pub.Close(ctx)
		_ = browser.Shutdown()
	}()
	if err := write(event{Kind: "ready"}); err != nil {
		return err
	}
	var browserLive bool
	var idleSince time.Time
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	ack := func(id uint64, err error) error {
		e := event{Kind: "ack", ID: id}
		if err != nil {
			e.Error = err.Error()
		}
		return write(e)
	}
	for {
		select {
		case <-control.ctx.Done():
			return nil
		case item := <-control.commands:
			c := item.value
			if item.err != nil {
				if err := ack(c.ID, item.err); err != nil {
					return err
				}
				continue
			}
			if !control.acceptsWork() && (c.Operation == "publish-set" || c.Operation == "browse-start" || c.Operation == "browse-refresh") {
				return nil
			}
			var err error
			switch c.Operation {
			case "publish-set":
				if c.Announcement == nil {
					err = errors.New("缺少发布内容")
				} else {
					pub.Set(*c.Announcement)
				}
			case "publish-clear":
				pub.Clear()
			case "browse-start":
				err = browser.Start(c.Interfaces)
				browserLive = err == nil
				if err != nil {
					_ = write(event{Kind: "browse-error", Error: err.Error()})
				}
			case "browse-refresh":
				err = browser.Refresh()
				if err != nil {
					_ = write(event{Kind: "browse-error", Error: err.Error()})
				}
			case "browse-close":
				err = browser.Close()
				browserLive = false
			case "shutdown":
				if err := ack(c.ID, nil); err != nil {
					return err
				}
				return nil
			default:
				err = fmt.Errorf("未知 discovery 操作：%s", c.Operation)
			}
			if err := ack(c.ID, err); err != nil {
				return err
			}
		case <-ticker.C:
			if !browserLive && pub.Status().State == discoverycontract.StatusIdle {
				if idleSince.IsZero() {
					idleSince = time.Now()
				} else if time.Since(idleSince) >= time.Second && len(control.commands) == 0 {
					_ = write(event{Kind: "idle"})
					return nil
				}
			} else {
				idleSince = time.Time{}
			}
		}
	}
}
