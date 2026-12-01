package androidcore

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"time"

	"github.com/ehzyil/connect-hub/internal/accesslog"
	"github.com/ehzyil/connect-hub/internal/routing"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
	"github.com/miekg/dns"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type dnsBinding struct {
	connection vpn.AppConnection
	prefix     string
}

type mobileDNS struct {
	manager  *vpn.Manager
	original contract.Underlay
	servers  []string
	domains  []string
	bindings map[string]dnsBinding
	current  func() bool
	slots    chan struct{}
	metadata accesslog.Metadata
}

func (d *mobileDNS) exchange(ctx context.Context, packet []byte) (result []byte, resultErr error) {
	query := new(dns.Msg)
	if len(packet) > 65535 || query.Unpack(packet) != nil || query.Response || query.Opcode != dns.OpcodeQuery || len(query.Question) != 1 {
		return nil, errors.New("invalid virtual DNS request")
	}
	parent := ctx
	ctx = accesslog.WithMetadata(ctx, d.metadata)
	ctx, operation, owner := d.manager.BeginAccess(ctx, "dns", "tun", "dns", net.JoinHostPort(query.Question[0].Name, "53"))
	operation.Event.Stage = "dns"
	var failure error
	defer func() {
		if !owner {
			return
		}
		if parent.Err() != nil {
			failure = parent.Err()
		}
		if failure == nil {
			failure = resultErr
		}
		if failure == nil {
			response := new(dns.Msg)
			if response.Unpack(result) != nil {
				failure = accesslog.Failure("dns_invalid_reply")
			} else {
				switch response.Rcode {
				case dns.RcodeSuccess:
				case dns.RcodeNameError:
					failure = accesslog.Failure("dns_nxdomain")
				case dns.RcodeRefused:
					failure = accesslog.Failure("dns_refused")
				default:
					failure = accesslog.Failure("dns_failed")
				}
			}
		}
		operation.Finish(failure)
	}()
	fail := func(rcode int, code string) ([]byte, error) {
		failure = accesslog.Failure(code)
		if code != "timeout" && code != "connect_failed" && code != "refused" && code != "unreachable" {
			operation.Event.Stage = accesslog.Stage(code)
		}
		if err := ctx.Err(); err != nil {
			failure = err
		}
		return new(dns.Msg).SetRcode(query, rcode).Pack()
	}
	name, err := routing.NormalizeHost(query.Question[0].Name)
	nameErr := err
	decision := d.manager.PreviewDNS(query.Question[0].Name, "")
	guarded := slices.ContainsFunc(d.domains, func(domain string) bool { return routing.DomainSpecificity(domain, name) > 0 })
	operation.Event.Managed = len(decision.Owners) > 0 || decision.GatewayID != "" || guarded
	operation.Event.RuleID = decision.RuleID
	operation.Event.PlannedPointIDs = append([]string{}, decision.Owners...)
	if query.Question[0].Qclass != dns.ClassINET || query.IsTsig() != nil || query.Question[0].Qtype == dns.TypeANY || query.Question[0].Qtype == dns.TypeAXFR || query.Question[0].Qtype == dns.TypeIXFR {
		return fail(dns.RcodeRefused, "dns_query_unsupported")
	}
	select {
	case d.slots <- struct{}{}:
		defer func() { <-d.slots }()
	default:
		return fail(dns.RcodeServerFailure, "flow_limit")
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	if !d.current() {
		return fail(dns.RcodeServerFailure, "resource_changed")
	}
	if nameErr != nil {
		return fail(dns.RcodeRefused, "invalid_target")
	}
	if decision.Action != "vpn" {
		if len(decision.Owners) > 0 || decision.GatewayID != "" || guarded {
			return fail(dns.RcodeServerFailure, decision.ReasonCode)
		}
		return d.public(ctx, query, operation)
	}
	if len(decision.Candidates) != 1 {
		return fail(dns.RcodeServerFailure, "ownership_conflict")
	}
	binding, found := d.bindings[decision.Candidates[0].ID]
	if !found || !binding.connection.Active() || binding.connection.MappedDNS == nil {
		return fail(dns.RcodeServerFailure, "resource_changed")
	}
	key, selectedCurrent, err := d.manager.SelectMappedDNS(packet)
	if err != nil || key != binding.connection.Key {
		return fail(dns.RcodeServerFailure, "mapping_expired")
	}
	finish, err := binding.connection.BeginPublication(binding.prefix)
	if err != nil {
		return fail(dns.RcodeServerFailure, "mapping_expired")
	}
	defer finish()
	started := time.Now()
	reply, err := binding.connection.MappedDNS(ctx, packet, binding.prefix)
	candidate := decision.Candidates[0]
	defer func() {
		attemptErr := failure
		if attemptErr == nil {
			attemptErr = dnsResponseError(result)
		}
		operation.AddAttempt(candidate.ID, candidate.Generation, candidate.Version, time.Since(started), attemptErr)
	}()
	if err != nil {
		return fail(dns.RcodeServerFailure, accesslog.ErrorCode(err))
	}
	response := new(dns.Msg)
	if response.Unpack(reply.DNS) != nil || !response.Response || response.Id != query.Id || len(response.Question) != 1 || response.Question[0] != query.Question[0] {
		return fail(dns.RcodeServerFailure, "dns_invalid_reply")
	}
	spent := time.Since(started)
	for _, alias := range reply.DNSAliases {
		if spent >= time.Duration(alias.TTL)*time.Second {
			return fail(dns.RcodeServerFailure, "mapping_expired")
		}
	}
	if ctx.Err() != nil || !d.current() || !selectedCurrent() {
		return fail(dns.RcodeServerFailure, "resource_changed")
	}
	// Every synthetic block route was installed before this engine started.
	// Stage happened in AppConnection.MappedDNS; Confirm precedes publication.
	if err := binding.connection.ConfirmAliases(reply.DNSAliases); err != nil {
		return fail(dns.RcodeServerFailure, "mapping_expired")
	}
	elapsed := uint32((spent + time.Second - 1) / time.Second)
	for _, section := range [][]dns.RR{response.Answer, response.Ns, response.Extra} {
		for _, record := range section {
			if record.Header().Rrtype != dns.TypeOPT {
				record.Header().Ttl -= min(record.Header().Ttl, elapsed)
			}
		}
	}
	if !d.current() || !selectedCurrent() {
		return fail(dns.RcodeServerFailure, "resource_changed")
	}
	return response.Pack()
}

func dnsResponseError(packet []byte) error {
	response := new(dns.Msg)
	if response.Unpack(packet) != nil {
		return accesslog.Failure("dns_invalid_reply")
	}
	switch response.Rcode {
	case dns.RcodeSuccess:
		return nil
	case dns.RcodeNameError:
		return accesslog.Failure("dns_nxdomain")
	case dns.RcodeRefused:
		return accesslog.Failure("dns_refused")
	default:
		return accesslog.Failure("dns_failed")
	}
}

func (d *mobileDNS) public(ctx context.Context, query *dns.Msg, operation *accesslog.Operation) ([]byte, error) {
	for _, server := range d.servers {
		for _, network := range []string{"udp4", "tcp4"} {
			started := time.Now()
			conn, err := d.original.DialContext(ctx, network, net.JoinHostPort(server, "53"))
			if err != nil {
				operation.AddAttempt("", 0, "", time.Since(started), err)
				continue
			}
			client := &dns.Client{Net: "udp", Timeout: 3 * time.Second}
			if network == "tcp4" {
				client.Net = "tcp"
			}
			response, _, err := client.ExchangeWithConnContext(ctx, query, &dns.Conn{Conn: conn})
			_ = conn.Close()
			if err != nil || response == nil || response.Truncated || !d.current() {
				if err == nil {
					err = accesslog.Failure("dns_invalid_reply")
				}
				operation.AddAttempt("", 0, "", time.Since(started), err)
				continue
			}
			packet, err := response.Pack()
			if err == nil {
				err = dnsResponseError(packet)
			}
			operation.AddAttempt("", 0, "", time.Since(started), err)
			return packet, nil
		}
	}
	return new(dns.Msg).SetRcode(query, dns.RcodeServerFailure).Pack()
}

func serveDNSTCP(ctx context.Context, conn net.Conn, exchange func(context.Context, []byte) ([]byte, error)) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	for {
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
		var length [2]byte
		if _, err := io.ReadFull(conn, length[:]); err != nil {
			return err
		}
		size := binary.BigEndian.Uint16(length[:])
		if size < 12 {
			return errors.New("invalid DNS TCP length")
		}
		packet := make([]byte, size)
		if _, err := io.ReadFull(conn, packet); err != nil {
			return err
		}
		response, err := exchange(ctx, packet)
		if err != nil {
			return err
		}
		if len(response) > 65535 {
			return errors.New("DNS reply too large")
		}
		binary.BigEndian.PutUint16(length[:], uint16(len(response)))
		encoded := append(length[:], response...)
		if n, err := conn.Write(encoded); err != nil {
			return err
		} else if n != len(encoded) {
			return io.ErrShortWrite
		}
	}
}

func serveDNSUDP(ctx context.Context, conn N.PacketConn, destination M.Socksaddr, exchange func(context.Context, []byte) ([]byte, error)) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	for {
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
		packet := buf.NewSize(65535)
		_, err := conn.ReadPacket(packet)
		if err != nil {
			packet.Release()
			return err
		}
		query := new(dns.Msg)
		if query.Unpack(packet.Bytes()) != nil {
			packet.Release()
			return errors.New("invalid UDP DNS request")
		}
		limit := 512
		if opt := query.IsEdns0(); opt != nil {
			limit = max(512, min(1232, int(opt.UDPSize())))
		}
		response, err := exchange(ctx, packet.Bytes())
		packet.Release()
		if err != nil {
			return err
		}
		if len(response) > limit {
			message := new(dns.Msg)
			if err := message.Unpack(response); err != nil {
				return err
			}
			message.Truncate(limit)
			response, err = message.Pack()
			if err != nil {
				return err
			}
		}
		out := buf.As(response)
		err = conn.WritePacket(out, destination)
		if err != nil {
			return err
		}
	}
}
