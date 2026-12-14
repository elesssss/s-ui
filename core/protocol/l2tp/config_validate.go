package l2tp

import (
	"fmt"
	"net"
	"net/netip"
)

// normalizeServerConfig applies the common, side-effect-free validation and
// defaults used by both the sing-box adapter and the exported Server API.
// NewServer calls this before creating a socket or address pool.
func normalizeServerConfig(cfg ServerConfig) (ServerConfig, error) {
	if cfg.ListenIP == "" {
		cfg.ListenIP = "0.0.0.0"
	}
	listenIP, err := netip.ParseAddr(cfg.ListenIP)
	if err != nil || !listenIP.Is4() || listenIP.Zone() != "" || listenIP.IsMulticast() ||
		(!listenIP.IsUnspecified() && !listenIP.IsGlobalUnicast() && !listenIP.IsLoopback() && !listenIP.IsLinkLocalUnicast()) {
		return ServerConfig{}, fmt.Errorf("l2tp: listen must be a valid unicast IP address")
	}
	cfg.ListenIP = listenIP.String()
	publicIP, err := netip.ParseAddr(cfg.PublicIP)
	if err != nil || !publicIP.Is4() || publicIP.IsUnspecified() || publicIP.IsMulticast() ||
		(!publicIP.IsGlobalUnicast() && !publicIP.IsLoopback() && !publicIP.IsLinkLocalUnicast()) {
		return ServerConfig{}, fmt.Errorf("l2tp: public_ip must be a concrete IPv4 address")
	}
	cfg.PublicIP = publicIP.String()
	if cfg.Port == 0 {
		cfg.Port = defaultPort
	}
	if cfg.Port < 1 || cfg.Port > 65535 || cfg.Port == nattPort {
		return ServerConfig{}, fmt.Errorf("l2tp: IKE port must be between 1 and 65535 and cannot be 4500")
	}
	if len(cfg.PSK) == 0 {
		return ServerConfig{}, fmt.Errorf("l2tp: PSK is required")
	}
	for name, password := range cfg.Users {
		if name == "" || password == "" {
			return ServerConfig{}, fmt.Errorf("l2tp: usernames and passwords must be non-empty")
		}
	}
	if cfg.Pool == "" {
		cfg.Pool = defaultPool
	}
	pool, err := netip.ParsePrefix(cfg.Pool)
	if err != nil || !pool.Addr().Is4() || pool.Bits() < 16 || pool.Bits() > 29 || pool != pool.Masked() || !pool.Addr().IsPrivate() {
		return ServerConfig{}, fmt.Errorf("l2tp: pool must be a canonical private IPv4 /16 through /29 subnet")
	}
	cfg.Pool = pool.String()
	cfg.DNS = append([]net.IP(nil), cfg.DNS...)
	for i, ip := range cfg.DNS {
		addr, ok := netip.AddrFromSlice(ip)
		if !ok || !addr.IsValid() {
			return ServerConfig{}, fmt.Errorf("l2tp: DNS entries must be valid IPv4 addresses")
		}
		addr = addr.Unmap()
		if !addr.Is4() || !addr.IsGlobalUnicast() {
			return ServerConfig{}, fmt.Errorf("l2tp: DNS entries must be concrete unicast IPv4 addresses")
		}
		for j := 0; j < i; j++ {
			previous, ok := netip.AddrFromSlice(cfg.DNS[j])
			if ok && previous.Unmap() == addr {
				return ServerConfig{}, fmt.Errorf("l2tp: duplicate DNS address")
			}
		}
		cfg.DNS[i] = net.IP(addr.AsSlice())
	}
	return cfg, nil
}
