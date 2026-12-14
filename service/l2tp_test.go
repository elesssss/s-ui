package service

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/core/protocol/l2tp"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestL2TPBackfillAndRuntimeUsers(t *testing.T) {
	s := enableTestService(t)
	db := database.GetDB()
	for i, config := range []string{`{"mixed":{"password":"ordinary"},"socks":{"password":"other"}}`, `{}`, `{"l2tp":{"password":"custom"}}`} {
		c := model.Client{Name: []string{"alice", "bob", "carol"}[i], Config: json.RawMessage(config), Inbounds: json.RawMessage("[]"), Links: json.RawMessage("[]"), Enable: true}
		if err := db.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.Client{}).Where("name = ?", "bob").Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"type":"l2tp","tag":"vpn","public_ip":"192.0.2.10","psk":"test"}`)
	if err := s.Save(db, "new", raw, "1,2,3,1", "localhost"); err != nil {
		t.Fatal(err)
	}
	var bob model.Client
	if err := db.First(&bob, 2).Error; err != nil {
		t.Fatal(err)
	}
	var config struct {
		User l2tp.User `json:"l2tp"`
	}
	if json.Unmarshal(bob.Config, &config) != nil || len(config.User.Password) != 10 {
		t.Fatal("disabled account was not backfilled")
	}
	if err := BackfillL2TP(); err != nil {
		t.Fatal(err)
	}
	var again model.Client
	if err := db.First(&again, 2).Error; err != nil || !bytes.Equal(again.Config, bob.Config) {
		t.Fatal("non-idempotent backfill")
	}
	configs, err := s.GetAllConfig(db)
	if err != nil || len(configs) != 1 {
		t.Fatalf("runtime config: %v", err)
	}
	var opts l2tp.Options
	if err := json.Unmarshal(configs[0], &opts); err != nil {
		t.Fatal(err)
	}
	if len(opts.Users) != 2 || opts.Users[0] != (l2tp.User{Name: "alice", Password: "ordinary"}) || opts.Users[1] != (l2tp.User{Name: "carol", Password: "custom"}) {
		t.Fatal("incorrect enabled credentials")
	}
	if err := s.Save(db, "new", json.RawMessage(`{"type":"l2tp","tag":"second","listen_port":1500,"public_ip":"192.0.2.11","psk":"test"}`), "", "localhost"); err == nil {
		t.Fatal("overlapping NAT-T ports accepted")
	}
}

func TestL2TPAuditRedaction(t *testing.T) {
	raw := json.RawMessage(`[{"name":"alice","config":{"l2tp":{"password":"secret"}},"links":[{"uri":"secret"}],"psk":"secret"}]`)
	result := string(auditData("clients", raw))
	if strings.Contains(result, "secret") || !strings.Contains(result, "alice") {
		t.Fatal("unexpected audit content")
	}
}

func TestL2TPSaveRollbackAndMaintenance(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"type":"l2tp","tag":"vpn","public_ip":"192.0.2.5","psk":"test-only"}`)
	if err := db.Exec(`CREATE TRIGGER fail_history BEFORE INSERT ON changes BEGIN SELECT RAISE(ABORT, 'history unavailable'); END;`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("inbounds", "new", raw, "", "admin", "localhost", ""); err == nil {
		t.Fatal("failed change log committed")
	}
	var count int64
	if err := db.Model(&model.Inbound{}).Where("tag = ?", "vpn").Count(&count).Error; err != nil || count != 0 {
		t.Fatal("inbound persisted after rollback")
	}
	if err := db.Exec("DROP TRIGGER fail_history").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("inbounds", "new", raw, "", "admin", "localhost", ""); err != nil {
		t.Fatal(err)
	}
	if corePtr.IsRunning() || !inboundEnabled(t, "vpn") {
		t.Fatal("unexpected maintenance save state")
	}
	var change model.Changes
	if err := db.Where("key = ?", "inbounds").Last(&change).Error; err != nil || bytes.Contains(change.Obj, []byte("test-only")) {
		t.Fatal("invalid history entry")
	}
}
