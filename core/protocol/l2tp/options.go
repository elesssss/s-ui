package l2tp

import (
	"context"
	"fmt"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/log"
)

const Type = "l2tp"

type User struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

type Options struct {
	Listen     string         `json:"listen,omitempty"`
	ListenPort uint16         `json:"listen_port,omitempty"`
	PublicIP   string         `json:"public_ip"`
	PSK        string         `json:"psk"`
	Pool       string         `json:"pool,omitempty"`
	Users      []User         `json:"users,omitempty"`
	Limits     ResourceLimits `json:"limits,omitempty"`
}

func (o *Options) Validate() error {
	users := make(map[string]string, len(o.Users))
	for _, u := range o.Users {
		if _, ok := users[u.Name]; ok {
			return fmt.Errorf("l2tp: duplicate user name")
		}
		users[u.Name] = u.Password
	}
	cfg, err := normalizeServerConfig(ServerConfig{
		ListenIP: o.Listen, PublicIP: o.PublicIP, Port: int(o.ListenPort),
		PSK: o.PSK, Users: users, Pool: o.Pool,
	})
	if err != nil {
		return err
	}
	limits := o.Limits.withDefaults()
	if err := limits.validate(); err != nil {
		return err
	}
	o.Listen, o.PublicIP, o.ListenPort, o.Pool, o.Limits = cfg.ListenIP, cfg.PublicIP, uint16(cfg.Port), cfg.Pool, limits
	return nil
}

func RegisterInbound(registry *inbound.Registry) {
	inbound.Register[Options](registry, Type, func(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, options Options) (adapter.Inbound, error) {
		if err := options.Validate(); err != nil {
			return nil, err
		}
		return newInbound(ctx, router, logger, tag, options)
	})
}
