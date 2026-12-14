package service

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"github.com/alireza0/s-ui/core/protocol/l2tp"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"gorm.io/gorm"
)

// selectPassword only considers credentials already present in the client.
// The order matches frontend/src/types/clients.ts.
func selectPassword(config map[string]json.RawMessage) (string, error) {
	for _, key := range []string{"l2tp", "mixed", "socks", "http", "anytls", "trojan", "naive", "hysteria2", "tuic", "hysteria"} {
		raw := config[key]
		if len(raw) == 0 {
			continue
		}
		var cred struct {
			Password string `json:"password"`
			Auth     string `json:"auth_str"`
		}
		if key == "l2tp" && bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		if err := json.Unmarshal(raw, &cred); err != nil {
			if key == "l2tp" {
				return "", fmt.Errorf("invalid L2TP credentials")
			}
			continue
		}
		if key == "hysteria" {
			cred.Password = cred.Auth
		}
		if cred.Password != "" {
			return cred.Password, nil
		}
	}
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	var password [10]byte
	for i := range password {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		password[i] = alphabet[n.Int64()]
	}
	return string(password[:]), nil
}

func ensureL2TPClient(tx *gorm.DB, c *model.Client, editing bool) error {
	var config map[string]json.RawMessage
	if len(c.Config) > 0 && json.Unmarshal(c.Config, &config) != nil {
		return fmt.Errorf("invalid client %d configuration", c.Id)
	}
	if editing && c.Id != 0 && (config["l2tp"] == nil || bytes.Equal(config["l2tp"], []byte("null"))) {
		var old model.Client
		if err := tx.Select("config").First(&old, c.Id).Error; err != nil {
			return err
		}
		var saved map[string]json.RawMessage
		if len(old.Config) > 0 && json.Unmarshal(old.Config, &saved) != nil {
			return fmt.Errorf("invalid client %d configuration", c.Id)
		}
		if config == nil {
			config = saved
		} else if saved["l2tp"] != nil {
			config["l2tp"] = saved["l2tp"]
		}
	}
	if config == nil {
		config = make(map[string]json.RawMessage)
	}
	password, err := selectPassword(config)
	if err != nil {
		return fmt.Errorf("client %d: %w", c.Id, err)
	}
	user := l2tp.User{Name: c.Name, Password: password}
	var current l2tp.User
	if json.Unmarshal(config["l2tp"], &current) == nil && current == user && len(c.Config) > 0 && !editing {
		return nil
	}
	config["l2tp"], err = json.Marshal(user)
	if err != nil {
		return err
	}
	c.Config, err = json.Marshal(config)
	return err
}

// Backfill only bound accounts. Reads of generated runtime config never
// generate credentials or write to SQLite.
func BackfillL2TP() error {
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		var ids []uint
		if err := tx.Model(&model.Inbound{}).Where("type = ?", l2tp.Type).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		return backfillBound(tx, ids)
	})
}

func backfillBound(tx *gorm.DB, ids []uint) error {
	var clients []model.Client
	return tx.Select("id", "name", "config").Where("EXISTS (SELECT 1 FROM json_each(CAST(clients.inbounds AS TEXT)) WHERE value IN ?)", ids).FindInBatches(&clients, 200, func(batch *gorm.DB, _ int) error {
		updated := 0
		for idx := range clients {
			c := &clients[idx]
			before := c.Config
			if err := ensureL2TPClient(tx, c, false); err != nil {
				return err
			}
			if !bytes.Equal(before, c.Config) {
				updated++
				if err := tx.Model(&model.Client{}).Where("id = ?", c.Id).UpdateColumn("config", c.Config).Error; err != nil {
					return err
				}
			}
		}
		logger.Debug("L2TP account batch scanned=", len(clients), " changed=", updated)
		return nil
	}).Error
}

func l2tpUsers(db *gorm.DB, condition string, args []any) ([]json.RawMessage, error) {
	var clients []model.Client
	if err := db.Select("id", "name", "config").Where("enable = ?", true).Where(condition, args...).Order("id").Find(&clients).Error; err != nil {
		return nil, err
	}
	users := make([]json.RawMessage, 0, len(clients))
	seen := make(map[string]bool, len(clients))
	for _, c := range clients {
		var stored struct {
			User l2tp.User `json:"l2tp"`
		}
		if json.Unmarshal(c.Config, &stored) != nil || c.Name == "" || stored.User.Password == "" || seen[c.Name] {
			return nil, fmt.Errorf("invalid L2TP account for client %d", c.Id)
		}
		seen[c.Name] = true
		stored.User.Name = c.Name
		raw, err := json.Marshal(stored.User)
		if err != nil {
			return nil, err
		}
		users = append(users, raw)
	}
	return users, nil
}

func validateL2TP(in *model.Inbound, request []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(request, &fields) != nil || strings.TrimSpace(in.Tag) == "" || in.TlsId != 0 || in.Tls != nil {
		return fmt.Errorf("invalid L2TP tag or TLS settings")
	}
	for _, key := range []string{"tls", "users"} {
		if v := fields[key]; len(v) > 0 && string(v) != "null" {
			return fmt.Errorf("l2tp: %s cannot be set on the inbound", key)
		}
	}
	var options l2tp.Options
	decoder := json.NewDecoder(bytes.NewReader(in.Options))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&options) != nil || options.Users != nil || (fields["listen_port"] != nil && options.ListenPort == 0) {
		return fmt.Errorf("l2tp: invalid or unsupported inbound options")
	}
	if err := options.Validate(); err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(in.Options, &raw); err != nil {
		return err
	}
	for k := range raw {
		switch k {
		case "listen", "listen_port", "pool", "psk", "public_ip", "limits":
		default:
			return fmt.Errorf("l2tp: unsupported option")
		}
	}
	raw["listen"], _ = json.Marshal(options.Listen)
	raw["listen_port"], _ = json.Marshal(options.ListenPort)
	raw["pool"], _ = json.Marshal(options.Pool)
	var err error
	in.Options, err = json.Marshal(raw)
	return err
}

func checkUDPBindings(tx *gorm.DB, in *model.Inbound) error {
	if !in.Enable {
		return nil
	}
	type binding struct {
		Listen  string          `json:"listen"`
		Port    uint16          `json:"listen_port"`
		Network json.RawMessage `json:"network"`
	}
	decode := func(row *model.Inbound) (binding, bool) {
		var b binding
		if json.Unmarshal(row.Options, &b) != nil {
			return b, false
		}
		switch row.Type {
		case "l2tp":
			if b.Port == 0 {
				b.Port = 500
			}
		case "hysteria", "hysteria2", "tuic", "shadowsocks", "direct", "tproxy", "naive":
			var networks []string
			if string(b.Network) == `"tcp"` || (json.Unmarshal(b.Network, &networks) == nil && len(networks) == 1 && networks[0] == "tcp") {
				return b, false
			}
		default:
			return b, false
		}
		return b, b.Port != 0
	}
	a, ok := decode(in)
	if !ok {
		return nil
	}
	var others []model.Inbound
	query := tx.Where("enable = ? AND id <> ?", true, in.Id)
	if in.Type != l2tp.Type {
		query = query.Where("type = ?", l2tp.Type)
	}
	if err := query.Find(&others).Error; err != nil {
		return err
	}
	wildcard := func(s string) bool { return s == "" || s == "0.0.0.0" || s == "::" }
	for _, other := range others {
		b, ok := decode(&other)
		if !ok || a.Listen != b.Listen && !wildcard(a.Listen) && !wildcard(b.Listen) {
			continue
		}
		if a.Port == b.Port || in.Type == l2tp.Type && (b.Port == 4500 || other.Type == l2tp.Type) || other.Type == l2tp.Type && a.Port == 4500 {
			return fmt.Errorf("L2TP UDP listener conflicts with inbound %q", other.Tag)
		}
	}
	return nil
}

// Never store or return credential copies through the change history.
func auditData(key string, data json.RawMessage) json.RawMessage {
	if key != "clients" && key != "inbounds" {
		return data
	}
	var obj any
	if json.Unmarshal(data, &obj) != nil {
		return nil
	}
	var redact func(any)
	redact = func(value any) {
		switch v := value.(type) {
		case []any:
			for _, x := range v {
				redact(x)
			}
		case map[string]any:
			for k, x := range v {
				switch strings.ToLower(k) {
				case "config", "links", "psk", "password", "auth_str", "users", "out_json":
					delete(v, k)
				default:
					redact(x)
				}
			}
		}
	}
	redact(obj)
	result, _ := json.Marshal(obj)
	return result
}
