package l2tp

import (
	"fmt"
	"io"
	"log/slog"
	"net"

	"github.com/alireza0/s-ui/core/protocol/l2tp/dataplane"
	engine "github.com/alireza0/s-ui/core/protocol/l2tp/internal/l2tp"
	"github.com/alireza0/s-ui/core/protocol/l2tp/internal/vlog"
)

// Adapted from l2tp-server 27336ec plus the 2026-12-14 worktree
// (GPL-3.0, source manifest 4aaff26add83f5e91449ce7d86cb96d33985fbd169c67f15c78056eb61773651).
// Only per-session userspace devices are supported in the panel.
const defaultPort = 500
const nattPort = 4500
const defaultPool = "10.20.0.0/24"

// ServerConfig configures an L2TP/IPsec responder and its userspace data path.
// PacketDevice carries one IPv4 packet per Read/Write; Close must unblock Read.
// Write receives client packets; Read supplies packets to send to the client.
type PacketDevice = io.ReadWriteCloser

// PacketDeviceFactory runs after PPP authentication and IPCP negotiation. Each
// session owns its device, including all connections opened by its network stack.
type PacketDeviceFactory func(username string, address net.IP, mtu uint16) (PacketDevice, error)

type ServerConfig struct {
	// PacketDeviceFactory replaces the OS TUN with a per-session userspace device.
	// The server closes every device on disconnect or shutdown. When set, no host
	// interface, route, forwarding rule, or NAT configuration is required.
	PacketDeviceFactory PacketDeviceFactory

	// ListenIP is the local IP to bind the IKE/ESP sockets on (default 0.0.0.0).
	ListenIP string
	// PublicIP is the server's address as clients reach it, used as the IKE
	// identity and phase-2 traffic selector.
	PublicIP string
	// Port is the combined IKE/ESP port (default 500).
	Port int
	// PSK authenticates the IPsec SA (required).
	PSK string
	// Users maps a username to its password for MS-CHAPv2 (at least one required).
	Users map[string]string
	// Pool is the internal address pool handed to clients, CIDR (default
	// 10.20.0.0/24). Its first host is the server's tunnel address.
	Pool string
	// DNS servers assigned to clients over IPCP.
	DNS    []net.IP
	Logger *slog.Logger
}

type Server struct{ eng *engine.Server }

func NewServer(cfg ServerConfig) (*Server, error) {
	var err error
	cfg, err = normalizeServerConfig(cfg)
	if err != nil {
		return nil, err
	}
	if len(cfg.Users) == 0 || cfg.PacketDeviceFactory == nil {
		return nil, fmt.Errorf("l2tp: users and a packet device factory are required")
	}
	logger := vlog.From(cfg.Logger)
	pool, gateway, err := dataplane.NewAddrPool(cfg.Pool)
	if err != nil {
		return nil, fmt.Errorf("l2tp: address pool: %w", err)
	}
	listenIP := net.ParseIP(cfg.ListenIP)
	// Two sockets: Main Mode arrives on the IKE port, and everything after the
	// NAT-T float — IKE behind the non-ESP marker, and UDP-encapsulated ESP —
	// arrives on 4500.
	ikeConn, err := listenServerUDP(listenIP, cfg.Port)
	if err != nil {
		return nil, fmt.Errorf("l2tp: bind %s:%d: %w", cfg.ListenIP, cfg.Port, err)
	}
	nattConn, err := listenServerUDP(listenIP, nattPort)
	if err != nil {
		ikeConn.Close()
		return nil, fmt.Errorf("l2tp: bind %s:%d: %w", cfg.ListenIP, nattPort, err)
	}
	eng := engine.NewServer(ikeConn, nattConn, nil, engine.ServerConfig{
		PSK:                 []byte(cfg.PSK),
		PacketDeviceFactory: cfg.PacketDeviceFactory,
		Users:               cfg.Users,
		PublicIP:            net.ParseIP(cfg.PublicIP),
		Pool:                pool,
		Gateway:             gateway,
		DNS:                 cfg.DNS,
		Logger:              logger,
	})
	return &Server{eng: eng}, nil
}

// listenServerUDP binds IPv4 endpoints as AF_INET even for 0.0.0.0. Go's
// generic "udp" listener otherwise prefers an IPv6 dual-stack socket for a
// wildcard. L2TP's IPv4 NAT-T data path needs no implicit IPv4-mapped socket.
func listenServerUDP(ip net.IP, port int) (*net.UDPConn, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: port})
	if err != nil {
		return nil, err
	}
	if err := conn.SetReadBuffer(4 << 20); err != nil {
		slog.Warn("l2tp: UDP read buffer tuning failed", "error", err)
	}
	if err := conn.SetWriteBuffer(4 << 20); err != nil {
		slog.Warn("l2tp: UDP write buffer tuning failed", "error", err)
	}
	return conn, nil
}

// ListenAndServe serves clients until Close. It blocks.
func (s *Server) ListenAndServe() error { return s.eng.Serve() }

func (s *Server) Close() error { return s.eng.Close() }
