//go:build linux && with_gvisor

package l2tp

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/alireza0/s-ui/core/usersession"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/log"
	dnsOutbound "github.com/sagernet/sing-box/protocol/dns"
	tun "github.com/sagernet/sing-tun"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
)

type Inbound struct {
	inbound.Adapter
	ctx      context.Context
	router   adapter.Router
	logger   log.ContextLogger
	options  Options
	budget   *resourceBudget
	mu       sync.Mutex
	op       sync.Mutex
	started  bool
	done     chan struct{}
	server   *Server
	closed   bool
	serveErr error
}

func newInbound(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, options Options) (adapter.Inbound, error) {
	return &Inbound{Adapter: inbound.NewAdapter(Type, tag), ctx: ctx, router: router, logger: logger, options: options, budget: newResourceBudget(options.Limits)}, nil
}

var _ usersession.Closer = (*Inbound)(nil)

func (i *Inbound) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	i.op.Lock()
	defer i.op.Unlock()
	if i.closed {
		return net.ErrClosed
	}
	if stage == adapter.StartStateInitialize {
		i.ctx = scope.Context()
		scope.Add(i.Close)
	}
	if stage != adapter.StartStatePostStart {
		return nil
	}
	i.started = true
	return i.apply(i.options.Users)
}

func (i *Inbound) UpdateUsers(users []User) error {
	i.op.Lock()
	defer i.op.Unlock()
	return i.apply(users)
}

// op serializes administrative operations. Workers never acquire it, so
// stopping a generation can wait for readers without holding the state lock.
func (i *Inbound) apply(next []User) error {
	if i.closed {
		return net.ErrClosed
	}
	options := i.options
	options.Users = slices.Clone(next)
	if err := options.Validate(); err != nil {
		return err
	}
	if !i.started {
		i.options = options
		return nil
	}
	users := make(map[string]string, len(next))
	for _, u := range next {
		users[u.Name] = u.Password
	}
	i.mu.Lock()
	current, failed := i.server, i.serveErr
	i.mu.Unlock()
	if len(next) == 0 || failed != nil {
		if err := i.stop(); err != nil {
			return err
		}
		current = nil
	}
	if current != nil {
		current.eng.UpdateUsers(users)
		i.options.Users = options.Users
		return nil
	}
	if len(next) == 0 {
		i.options.Users = nil
		return nil
	}
	pool := netip.MustParsePrefix(options.Pool)
	gateway := pool.Addr().Next()
	srv, err := NewServer(ServerConfig{
		ListenIP: options.Listen, PublicIP: options.PublicIP, Port: int(options.ListenPort),
		PSK: options.PSK, Users: users, Pool: options.Pool,
		Logger: slog.New(protocolLogHandler{logger: i.logger}),
		DNS:    []net.IP{net.IP(gateway.AsSlice())},
		PacketDeviceFactory: func(user string, address net.IP, mtu uint16) (PacketDevice, error) {
			return newSessionDevice(i.ctx, i, user, netip.MustParseAddr(address.String()), netip.PrefixFrom(gateway, pool.Bits()), mtu)
		},
	})
	if err != nil {
		i.mu.Lock()
		i.serveErr = err
		i.mu.Unlock()
		return err
	}
	done := make(chan struct{})
	i.mu.Lock()
	i.server, i.done, i.serveErr = srv, done, nil
	i.options.Users = options.Users
	i.mu.Unlock()
	go i.runServer(srv, done)
	i.logger.Info("L2TP/IPsec listening on ", i.options.Listen, ":", i.options.ListenPort, " and UDP/4500")
	return nil
}

func (i *Inbound) stop() error {
	i.mu.Lock()
	srv, done := i.server, i.done
	i.server, i.done, i.serveErr = nil, nil, nil
	i.mu.Unlock()
	if srv == nil {
		return nil
	}
	err := srv.Close()
	<-done
	return err
}

func (i *Inbound) Close() error {
	i.op.Lock()
	defer i.op.Unlock()
	i.closed = true
	return i.stop()
}

func (i *Inbound) KickUserSessions(user string) int {
	i.mu.Lock()
	srv := i.server
	i.mu.Unlock()
	if srv == nil {
		return 0
	}
	return srv.eng.KickUserSessions(user)
}

func (i *Inbound) CloseUserSessions(keep map[string]struct{}) int {
	i.mu.Lock()
	srv := i.server
	i.mu.Unlock()
	if srv == nil {
		return 0
	}
	return srv.eng.CloseUserSessions(keep)
}

// One handler and stack per authenticated PPP session prevents address reuse
// from inheriting a previous user's connections or routing identity.
type sessionHandler struct {
	inbound   *Inbound
	user      string
	address   netip.Addr
	gateway   netip.Addr
	ctx       context.Context
	flowMu    sync.Mutex
	flows     map[*flowLease]struct{}
	udpFlows  uint32
	closed    bool
	icmpMu    sync.Mutex
	icmpPorts map[tun.Port]*sessionICMPPort
}

func (h *sessionHandler) metadata(network string, source, destination M.Socksaddr) adapter.InboundContext {
	return adapter.InboundContext{Inbound: h.inbound.Tag(), InboundType: Type, User: h.user, Network: network, Source: source, Destination: destination}
}

func (h *sessionHandler) JudgeFlow(network uint8, source, destination netip.AddrPort, firstPacket []byte) tun.FlowVerdict {
	if source.Addr() != h.address {
		return tun.FlowVerdict{Action: tun.ActionDrop}
	}
	// The PPP gateway is virtual. Keep its DNS requests inside this Box.
	if network == 17 && destination.Addr() == h.gateway && destination.Port() == 53 {
		return tun.FlowVerdict{Action: tun.ActionHijackDNS}
	}
	// Always enter Route*ConnectionEx with the authenticated User attached.
	// A packet-level bypass would skip the panel's tracking and quota hooks.
	if network == 6 || network == 17 {
		return tun.FlowVerdict{Action: tun.ActionAccept}
	}
	if network == 1 {
		return h.judgeICMP(source, destination, firstPacket)
	}
	return tun.FlowVerdict{Action: tun.ActionReject}
}

func (h *sessionHandler) NewConnectionEx(ctx context.Context, conn net.Conn, source, destination M.Socksaddr, onClose N.CloseHandlerFunc) {
	lease, err := h.reserveFlow(false, conn.Close, onClose)
	if err != nil {
		_ = conn.Close()
		if onClose != nil {
			onClose(err)
		}
		return
	}
	if destination.Addr == h.gateway && destination.Port == 53 {
		go func() {
			dns := service.FromContext[adapter.DNSRouter](h.inbound.ctx)
			var result error
			if dns == nil {
				result = fmt.Errorf("l2tp: DNS unavailable")
			} else if result = N.ReportConnHandshakeSuccess(conn, conn); result == nil {
				result = dnsOutbound.NewDNSConnection(log.ContextWithNewID(h.ctx), dns, conn, h.metadata(N.NetworkTCP, source, destination))
			}
			_ = conn.Close()
			lease.close(result)
		}()
		return
	}
	h.inbound.router.RouteConnectionEx(log.ContextWithNewID(ctx), &budgetConn{Conn: conn, lease: lease}, h.metadata(N.NetworkTCP, source, destination), lease.close)
}

func (h *sessionHandler) NewPacketConnectionEx(ctx context.Context, conn N.PacketConn, source, destination M.Socksaddr, onClose N.CloseHandlerFunc) {
	lease, err := h.reserveFlow(true, conn.Close, onClose)
	if err != nil {
		_ = conn.Close()
		if onClose != nil {
			onClose(err)
		}
		return
	}
	h.inbound.router.RoutePacketConnectionEx(log.ContextWithNewID(ctx), &budgetPacketConn{PacketConn: conn, lease: lease}, h.metadata(N.NetworkUDP, source, destination), lease.close)
}

func (h *sessionHandler) NewDNSPacket(payload []byte, source, destination M.Socksaddr, writer N.PacketWriter) {
	if h.ctx == nil || h.ctx.Err() != nil {
		return
	}
	h.inbound.router.HijackDNSPacket(log.ContextWithNewID(h.ctx), payload, writer, h.metadata(N.NetworkUDP, source, destination))
}

func newSessionDevice(ctx context.Context, i *Inbound, user string, address netip.Addr, gateway netip.Prefix, mtu uint16) (*packetDevice, error) {
	return buildSessionDevice(ctx, i, user, address, gateway, mtu, tun.NewStack)
}

func buildSessionDevice(ctx context.Context, i *Inbound, user string, address netip.Addr, gateway netip.Prefix, mtu uint16, factory func(string, tun.StackOptions) (tun.Stack, error)) (*packetDevice, error) {
	release := i.resourceBudget().reserve(user, true)
	if release == nil {
		return nil, fmt.Errorf("l2tp: session resource limit exceeded")
	}
	d := newPacketDevice(ctx, mtu)
	d.release = release
	h := &sessionHandler{inbound: i, user: user, address: address, gateway: gateway.Addr(), ctx: d.ctx}
	d.handler = h
	stack, err := factory("gvisor", tun.StackOptions{
		Context: d.ctx, Tun: d, TunOptions: tun.Options{MTU: uint32(mtu), Inet4Address: []netip.Prefix{gateway}},
		UDPTimeout: 5 * time.Minute, ICMPTimeout: time.Second,
		UDPNATMax: i.resourceBudget().limits.UDPNATPerSession,
		Handler:   h, Logger: i.logger,
	})
	if err != nil {
		d.Close()
		return nil, err
	}
	d.stack = stack
	if err = stack.Start(); err != nil {
		d.Close()
		return nil, fmt.Errorf("l2tp: start userspace stack: %w", err)
	}
	return d, nil
}

// HealthError lets the panel distinguish a live process from a dead listener.
func (i *Inbound) HealthError() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.serveErr
}

func (i *Inbound) runServer(srv *Server, done chan struct{}) {
	defer close(done)
	err := srv.ListenAndServe()
	i.recordExit(srv, err)
}

func (i *Inbound) recordExit(srv *Server, err error) {
	i.mu.Lock()
	if i.server != srv {
		i.mu.Unlock()
		return
	}
	if err == nil {
		err = fmt.Errorf("l2tp: listener exited unexpectedly")
	}
	i.serveErr = err
	i.mu.Unlock()
	i.logger.Error("L2TP listener stopped: ", err)
	_ = srv.Close()
}
