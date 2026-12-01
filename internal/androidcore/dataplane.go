package androidcore

import (
	"context"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ehzyil/connect-hub/internal/accesslog"
	"github.com/ehzyil/connect-hub/internal/netpolicy"
	"github.com/ehzyil/connect-hub/internal/packetstack"
	"github.com/ehzyil/connect-hub/internal/proxy"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type dataPlane struct {
	ctx        context.Context
	cancel     context.CancelFunc
	manager    *vpn.Manager
	original   contract.Underlay
	guards     []netpolicy.Range
	device     *PacketDevice
	stack      *packetstack.Stack
	slots      chan struct{}
	failed     atomic.Bool
	once       sync.Once
	flows      sync.WaitGroup
	mu         sync.Mutex
	closing    bool
	dnsAddress string
	dns        *mobileDNS
}

func startDataPlane(ctx context.Context, file *os.File, manager *vpn.Manager, original contract.Underlay, guards []netpolicy.Range, dnsAddress string, dnsEngine *mobileDNS) (*dataPlane, error) {
	device, err := NewPacketDevice(file)
	if err != nil {
		return nil, err
	}
	life, cancel := context.WithCancel(ctx)
	p := &dataPlane{ctx: life, cancel: cancel, manager: manager, original: original,
		guards: append([]netpolicy.Range(nil), guards...), device: device, slots: make(chan struct{}, 512)}
	p.dnsAddress, p.dns = dnsAddress, dnsEngine
	p.stack = packetstack.New(life, device, p)
	if err := p.stack.Start(); err != nil {
		_ = device.Close()
		cancel()
		_ = p.stack.Close()
		return nil, err
	}
	return p, nil
}

func (p *dataPlane) acquire() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closing || p.ctx.Err() != nil {
		return net.ErrClosed
	}
	select {
	case p.slots <- struct{}{}:
		p.flows.Add(1)
		return nil
	default:
		return accesslog.Failure("flow_limit")
	}
}

func (p *dataPlane) release() { <-p.slots; p.flows.Done() }
func (p *dataPlane) routeContext() context.Context {
	ctx := vpn.WithCapturedOwnership(p.ctx, p.guards)
	if p.dns != nil {
		ctx = accesslog.WithMetadata(ctx, p.dns.metadata)
	}
	return vpn.WithOriginalDial(ctx, p.original.DialContext)
}

func (p *dataPlane) NewConnection(_ context.Context, incoming net.Conn, metadata M.Metadata) error {
	if err := p.acquire(); err != nil {
		p.recordRejection("tcp4", metadata.Destination.String(), err)
		return err
	}
	defer p.release()
	if metadata.Destination.Addr.String() == p.dnsAddress && metadata.Destination.Port == 53 {
		return serveDNSTCP(p.ctx, incoming, p.dns.exchange)
	}
	ctx, cancel := context.WithTimeout(p.routeContext(), 15*time.Second)
	upstream, err := p.manager.DialCaptured(ctx, "tcp4", metadata.Destination.String())
	cancel()
	if err != nil {
		return err
	}
	defer upstream.Close()
	stop := context.AfterFunc(p.ctx, func() { _ = incoming.Close(); _ = upstream.Close() })
	defer stop()
	proxy.Relay(incoming, upstream)
	return nil
}

func (p *dataPlane) NewPacketConnection(_ context.Context, incoming N.PacketConn, metadata M.Metadata) error {
	if err := p.acquire(); err != nil {
		p.recordRejection("udp4", metadata.Destination.String(), err)
		return err
	}
	defer p.release()
	if metadata.Destination.Addr.String() == p.dnsAddress && metadata.Destination.Port == 53 {
		return serveDNSUDP(p.ctx, incoming, metadata.Destination, p.dns.exchange)
	}
	ctx, cancel := context.WithTimeout(p.routeContext(), 15*time.Second)
	upstream, err := p.manager.DialCapturedUDP(ctx, metadata.Destination.String())
	cancel()
	if err != nil {
		return err
	}
	defer upstream.Close()
	packetstack.RelayUDP(p.ctx, incoming, metadata.Destination, upstream)
	return nil
}

func (p *dataPlane) recordRejection(network, address string, err error) {
	if p.ctx.Err() == nil && accesslog.ErrorCode(err) == "flow_limit" && p.manager != nil {
		p.manager.RecordAccessRejection(p.routeContext(), network, address, err)
	}
}

func (p *dataPlane) NewError(context.Context, error) {
	p.failed.Store(true)
	p.cancel()
	// The callback may run inside a stack read/write goroutine; never wait for
	// that same goroutine from its callback.
	go p.Close()
}

func (p *dataPlane) Close() {
	p.once.Do(func() {
		p.mu.Lock()
		p.closing = true
		p.mu.Unlock()
		p.cancel()
		_ = p.device.Close()
		_ = p.stack.Close()
		p.flows.Wait()
		_ = p.original.Close()
	})
}
