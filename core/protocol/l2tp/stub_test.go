//go:build !linux || !with_gvisor

package l2tp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestUnsupportedBuildRejectsL2TPAtCreation(t *testing.T) {
	var options Options
	if err := json.Unmarshal([]byte(`{"public_ip":"192.0.2.1","psk":"test"}`), &options); err != nil {
		t.Fatal(err)
	}
	if err := options.Validate(); err != nil {
		t.Fatal(err)
	}
	in, err := newInbound(context.Background(), nil, nil, "vpn", options)
	if in != nil || err == nil || !strings.Contains(err.Error(), "Linux") || !strings.Contains(err.Error(), "with_gvisor") {
		t.Fatalf("missing platform or build tag in error: %v", err)
	}
}
