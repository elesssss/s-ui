package l2tp

import (
	"net"
	"testing"
)

func TestAccountGenerationAndSiblingCalls(t *testing.T) {
	s, p, policy := concurrentServerFixture(t)
	control := newConcurrentControl(t, s, p, policy, 41000, 10)
	defer s.removeControl(control, net.ErrClosed)
	original := map[string]string{"alice": "a", "bob": "b"}
	s.UpdateUsers(original)
	original["alice"] = "changed outside server"
	for id := uint16(1); id <= 3; id++ {
		startConcurrentCall(control, id)
	}
	alice, bob, pending := control.calls[1], control.calls[2], control.calls[3]
	for call, user := range map[*serverCall]string{alice: "alice", bob: "bob", pending: "alice"} {
		if pw, ok := call.lookupPassword(user); !ok || pw != user[:1] {
			t.Fatal("credentials were not copied")
		}
	}
	if _, err := alice.assignIP("alice"); err != nil {
		t.Fatal(err)
	}
	s.UpdateUsers(map[string]string{"bob": "b", "alice": "new"})
	s.UpdateUsers(map[string]string{"bob": "b", "alice": "a"})
	if _, err := pending.assignIP("alice"); err == nil {
		t.Fatal("accepted a stale proof after password rotation")
	}
	if _, err := bob.assignIP("bob"); err != nil {
		t.Fatal(err)
	}
	alice.mu.Lock()
	revoked := alice.draining || alice.closed
	alice.mu.Unlock()
	if !revoked || s.KickUserSessions("alice") != 0 {
		t.Fatal("old session survived password rotation")
	}
	if n := s.CloseUserSessions(map[string]struct{}{"bob": {}}); n != 0 {
		t.Fatal("disconnected an unchanged sibling")
	}
	if n := s.KickUserSessions("bob"); n != 1 {
		t.Fatalf("kick count %d", n)
	}
}
