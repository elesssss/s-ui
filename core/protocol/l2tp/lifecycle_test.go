//go:build linux && with_gvisor

package l2tp

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
)

func TestScopeCloseClosesInbound(t *testing.T) {
	ctx := context.Background()
	logger := log.NewNOPFactory().Logger()
	scope := adapter.NewScope(ctx, logger)
	opts := Options{PSK: "test", PublicIP: "192.0.2.20"}
	if err := opts.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, err := newInbound(ctx, nil, logger, "empty", opts)
	if err != nil {
		t.Fatal(err)
	}
	in := raw.(*Inbound)
	for _, stage := range []adapter.StartStage{adapter.StartStateInitialize, adapter.StartStatePostStart} {
		if err := in.Start(stage, scope); err != nil {
			t.Fatal(err)
		}
	}
	if err := in.UpdateUsers(nil); err != nil || in.server != nil || in.HealthError() != nil {
		t.Fatalf("idle listener: %v", err)
	}
	if err := scope.Close(); err != nil {
		t.Fatal(err)
	}
	if err := in.UpdateUsers(nil); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("closed listener accepted updates: %v", err)
	}
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLateListenerExitIgnored(t *testing.T) {
	current := &Server{}
	in := &Inbound{server: current}
	in.recordExit(&Server{}, errors.New("previous listener"))
	if in.server != current || in.HealthError() != nil {
		t.Fatal("stale listener changed active generation")
	}
}
