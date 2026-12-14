//go:build linux && with_gvisor

package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestL2TPPanelListenerRecovery(t *testing.T) {
	listen := func(port int) (*net.UDPConn, error) {
		return net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2), Port: port})
	}
	blocker, err := listen(4500)
	if errors.Is(err, syscall.EADDRINUSE) {
		t.Skip("loopback NAT-T port already in use")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	probe, err := listen(0)
	if err != nil {
		t.Fatal(err)
	}
	port := probe.LocalAddr().(*net.UDPAddr).Port
	probe.Close()
	checkPort := func(port int, bound bool) {
		t.Helper()
		c, err := listen(port)
		if c != nil {
			c.Close()
		}
		if (bound && !errors.Is(err, syscall.EADDRINUSE)) || (!bound && err != nil) {
			t.Fatalf("UDP port %d, want bound=%t, listen error: %v", port, bound, err)
		}
	}
	s := lifecycleService(t)
	var inbound model.Inbound
	previousUpdate := LastUpdate
	t.Cleanup(func() {
		_ = s.StopCore()
		clearPendingInbound(inbound.Id)
		LastUpdate = previousUpdate
	})
	if err := corePtr.Start([]byte(`{"log":{"level":"error"}}`)); err != nil {
		t.Fatal(err)
	}
	save := func(obj, act, raw string) error {
		_, err := s.Save(obj, act, json.RawMessage(raw), "", "admin", "localhost", "")
		return err
	}
	in := fmt.Sprintf(`{"type":"l2tp","tag":"vpn","listen":"127.0.0.2","listen_port":%d,"public_ip":"127.0.0.2","psk":"test"}`, port)
	if err := save("inbounds", "new", in); err != nil {
		t.Fatal(err)
	}
	checkPort(port, false)
	if err := database.GetDB().Where("tag = ?", "vpn").First(&inbound).Error; err != nil {
		t.Fatal(err)
	}
	client := func(id uint, enabled bool) string {
		return fmt.Sprintf(`{"id":%d,"name":"alice","enable":%t,"config":{"l2tp":{"password":"test"}},"inbounds":[%d],"links":[]}`, id, enabled, inbound.Id)
	}
	if err := save("clients", "new", client(0, true)); err == nil || !strings.Contains(err.Error(), "saved, but failed to apply") || !applyFailed.Load() {
		t.Fatalf("expected post-commit listener failure, got %v", err)
	}
	checkPort(port, false)
	var row model.Client
	if err := database.GetDB().Where("name = ?", "alice").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	blocker.Close()
	nextInboundRetry = time.Time{}
	if err := s.StartCore(); err != nil || applyFailed.Load() {
		t.Fatalf("retry failed: %v", err)
	}
	checkPort(port, true)
	checkPort(4500, true)
	for _, enabled := range []bool{false, true} {
		if err := save("clients", "edit", client(row.Id, enabled)); err != nil {
			t.Fatal(err)
		}
		checkPort(port, enabled)
		checkPort(4500, enabled)
	}
	if err := s.StopCore(); err != nil {
		t.Fatal(err)
	}
	checkPort(port, false)
	checkPort(4500, false)
	cfg, err := s.GetConfig(`{"log":{"level":"error"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := corePtr.Start(*cfg); err != nil {
		t.Fatal(err)
	}
	checkPort(port, true)
	checkPort(4500, true)
	if err := save("clients", "del", fmt.Sprint(row.Id)); err != nil {
		t.Fatal(err)
	}
	checkPort(port, false)
	checkPort(4500, false)
	if err := save("inbounds", "del", `"vpn"`); err != nil {
		t.Fatal(err)
	}
}
