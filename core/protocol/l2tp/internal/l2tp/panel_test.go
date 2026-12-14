//go:build linux && with_gvisor

package l2tp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/alireza0/s-ui/core"
	engine "github.com/alireza0/s-ui/core/protocol/l2tp/internal/l2tp"
	"github.com/alireza0/s-ui/cronjob"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/service"
	"github.com/op/go-logging"
	"github.com/sagernet/gvisor/pkg/buffer"
	"github.com/sagernet/gvisor/pkg/tcpip"
	"github.com/sagernet/gvisor/pkg/tcpip/adapters/gonet"
	"github.com/sagernet/gvisor/pkg/tcpip/header"
	"github.com/sagernet/gvisor/pkg/tcpip/link/channel"
	"github.com/sagernet/gvisor/pkg/tcpip/network/ipv4"
	gs "github.com/sagernet/gvisor/pkg/tcpip/stack"
	"github.com/sagernet/gvisor/pkg/tcpip/transport/tcp"
	"github.com/sagernet/gvisor/pkg/tcpip/transport/udp"
	"golang.org/x/net/dns/dnsmessage"
)

// The client owns an isolated IP stack. Only the encrypted transport and
// the local echo services use host sockets. No host TUN or routes are needed.
type clientDevice struct {
	*channel.Endpoint
	ctx context.Context
}

func (d clientDevice) Read(p []byte) (int, error) {
	b := d.ReadContext(d.ctx)
	if b == nil {
		return 0, io.EOF
	}
	defer b.DecRef()
	v := b.ToView()
	defer v.Release()
	return copy(p, v.AsSlice()), nil
}

func (d clientDevice) Write(p []byte) (int, error) {
	b := gs.NewPacketBuffer(gs.PacketBufferOptions{Payload: buffer.MakeWithData(append([]byte(nil), p...))})
	defer b.DecRef()
	d.InjectInbound(ipv4.ProtocolNumber, b)
	return len(p), nil
}

func dialPanel(t *testing.T, port int, user, password string) (*gs.Stack, engine.NetConfig) {
	t.Helper()
	ip := net.IPv4(127, 0, 0, 1)
	sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Fatal(err)
	}
	s := gs.New(gs.Options{NetworkProtocols: []gs.NetworkProtocolFactory{ipv4.NewProtocol}, TransportProtocols: []gs.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol}})
	ctx, cancel := context.WithCancel(t.Context())
	d := clientDevice{channel.New(128, 1400, ""), ctx}
	c := engine.NewClient(sock, d, engine.ClientConfig{ServerIP: ip, LocalIP: ip, IKEPort: port, Username: user, Password: password, PSK: []byte("panel-test")})
	t.Cleanup(func() { c.Close(); cancel(); s.Close(); d.Close() })
	if e := s.CreateNIC(1, d.Endpoint); e != nil {
		t.Fatal(e)
	}
	timeout, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	cfg, err := c.Handshake(timeout)
	if err != nil {
		t.Fatalf("%s dial: %v", user, err)
	}
	if len(cfg.DNS) == 0 || !cfg.DNS[0].Equal(cfg.Gateway) {
		t.Fatalf("%s: missing PPP gateway DNS", user)
	}
	addr := tcpip.AddrFrom4([4]byte(cfg.AssignedIP.To4()))
	if e := s.AddProtocolAddress(1, tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: addr.WithPrefix()}, gs.AddressProperties{}); e != nil {
		t.Fatal(e)
	}
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	return s, cfg
}

func TestPanelL2TPFullPipeline(t *testing.T) {
	ip := net.IPv4(127, 0, 0, 1)
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: 4500})
	if errors.Is(err, syscall.EADDRINUSE) {
		t.Skip("loopback NAT-T port already in use")
	}
	if err != nil {
		t.Fatal(err)
	}
	probe.Close()
	probe, err = net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Fatal(err)
	}
	port := probe.LocalAddr().(*net.UDPAddr).Port
	probe.Close()
	u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { u.Close() })
	go func() {
		b := make([]byte, 2048)
		for {
			n, addr, err := u.ReadFromUDP(b)
			if err != nil {
				return
			}
			_, _ = u.WriteToUDP(b[:n], addr)
		}
	}()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(conn, conn) }()
		}
	}()
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	db, err := database.GetDB().DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	logger.InitLogger(logging.ERROR)
	c := core.NewCore()
	panel := service.NewConfigService(c)
	err = c.Start([]byte(`{
        "log":{"level":"error"},
        "dns":{"rules":[{"domain":"panel.test","action":"predefined","answer":["panel.test. 30 IN A 192.0.2.1"]},{"action":"reject"}]},
        "outbounds":[{"type":"direct","tag":"a"},{"type":"direct","tag":"b"}],
        "route":{"rules":[
            {"auth_user":"alice","action":"route","override_address":"127.0.0.1","outbound":"a"},
            {"auth_user":"bob","action":"route","override_address":"127.0.0.1","outbound":"b"},
            {"action":"reject"}
        ]}
    }`))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Stop() })
	save := func(obj, act, raw string) {
		t.Helper()
		if _, err := panel.Save(obj, act, json.RawMessage(raw), "", "admin", "localhost", ""); err != nil {
			t.Fatal(err)
		}
	}
	save("inbounds", "new", fmt.Sprintf(`{"tag":"vpn","type":"l2tp","listen":"127.0.0.1","public_ip":"127.0.0.1","listen_port":%d,"psk":"panel-test"}`, port))
	var in model.Inbound
	if err := database.GetDB().Where("tag = ?", "vpn").First(&in).Error; err != nil {
		t.Fatal(err)
	}
	account := func(id uint, user, password string) string {
		return fmt.Sprintf(`{"id":%d,"name":%q,"enable":true,"config":{"l2tp":{"password":%q}},"inbounds":[%d],"links":[]}`, id, user, password, in.Id)
	}
	save("clients", "new", account(0, "alice", "one"))
	save("clients", "new", account(0, "bob", "two"))
	alice, acfg := dialPanel(t, port, "alice", "one")
	bob, bcfg := dialPanel(t, port, "bob", "two")
	if acfg.AssignedIP.Equal(bcfg.AssignedIP) {
		t.Fatal("duplicate client IP")
	}
	echo := func(conn net.Conn, payload string) {
		t.Helper()
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		if _, err := io.WriteString(conn, payload); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, len(payload))
		if _, err := io.ReadFull(conn, b); err != nil || string(b) != payload {
			t.Fatalf("echo %s: %v", payload, err)
		}
	}
	check := func(s *gs.Stack, cfg engine.NetConfig, user, tag string) net.Conn {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		dst := tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4([4]byte{198, 18, 0, 1}), Port: uint16(l.Addr().(*net.TCPAddr).Port)}
		tc, err := gonet.DialContextTCP(ctx, s, dst, ipv4.ProtocolNumber)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tc.Close() })
		echo(tc, user)
		dst.Port = uint16(u.LocalAddr().(*net.UDPAddr).Port)
		uc, err := gonet.DialUDP(s, nil, &dst, ipv4.ProtocolNumber)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { uc.Close() })
		echo(uc, user)
		dst.Addr = tcpip.AddrFrom4([4]byte(cfg.DNS[0].To4()))
		dst.Port = 53
		resolver, err := gonet.DialUDP(s, nil, &dst, ipv4.ProtocolNumber)
		if err != nil {
			t.Fatal(err)
		}
		defer resolver.Close()
		resolver.SetDeadline(time.Now().Add(3 * time.Second))
		q := dnsmessage.Message{
			Header:    dnsmessage.Header{ID: 15, RecursionDesired: true},
			Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("panel.test."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
		}
		query, err := q.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := resolver.Write(query); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 1500)
		n, err := resolver.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		var answer dnsmessage.Message
		if err := answer.Unpack(buf[:n]); err != nil || answer.ID != q.ID || !answer.Response || len(answer.Answers) != 1 {
			t.Fatalf("invalid DNS reply for %s: %v", user, err)
		}
		record, ok := answer.Answers[0].Body.(*dnsmessage.AResource)
		if !ok || record.A != [4]byte{192, 0, 2, 1} {
			t.Fatalf("wrong DNS result for %s", user)
		}
		// The forwarding goroutine updates counters after writing. A loopback
		// reply can arrive before the upload counter is published.
		tracker := c.GetInstance().SessionTracker()
		deadline := time.Now().Add(2 * time.Second)
		for {
			seen := map[string]bool{}
			sessions := tracker.Sessions()
			for _, v := range sessions {
				if v.User == user && v.Inbound == "vpn" && v.Outbound == tag && v.Upload == int64(len(user)) && v.Download == int64(len(user)) {
					seen[v.Network] = true
				}
			}
			if seen["tcp"] && seen["udp"] {
				return tc
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s tracking: %+v", user, sessions)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	old := check(alice, acfg, "alice", "a")
	stable := check(bob, bcfg, "bob", "b")
	var row model.Client
	if err := database.GetDB().Where("name = ?", "alice").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	save("clients", "edit", account(row.Id, "alice", "new"))
	assertRevoked := func(old net.Conn) {
		t.Helper()
		old.SetDeadline(time.Now().Add(500 * time.Millisecond))
		if _, err := old.Write([]byte("x")); err == nil {
			if _, err := old.Read(make([]byte, 1)); err == nil {
				t.Fatal("revoked PPP session still transmitted")
			}
		}
	}
	assertRevoked(old)
	echo(stable, "still online")
	fresh, cfg := dialPanel(t, port, "alice", "new")
	renewed := check(fresh, cfg, "alice", "a")
	if err := database.GetDB().Model(&row).Update("expiry", time.Now().Unix()-60).Error; err != nil {
		t.Fatal(err)
	}
	cronjob.NewDepleteJob().Run()
	if err := database.GetDB().First(&row, row.Id).Error; err != nil || row.Enable {
		t.Fatalf("expired account still enabled: %v", err)
	}
	assertRevoked(renewed)
	echo(stable, "uninterrupted")
}
