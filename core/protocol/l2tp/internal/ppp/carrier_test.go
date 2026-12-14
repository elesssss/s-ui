package ppp

import (
	"bytes"
	"testing"
)

func TestCarrierProofRequiresFreshChallengeAndOriginalAccount(t *testing.T) {
	s, _, _ := auditServer(t)
	s.phase, s.username, s.password = phaseUp, "alice", "test-only"
	p, err := s.NewCarrierProof()
	if err != nil {
		t.Fatal(err)
	}
	body, _, _, err := buildResponse(p.challenge, "alice", "test-only")
	if err != nil {
		t.Fatal(err)
	}
	frame := encodeFrame(ProtocolCHAP, cpPacket{Code: chapResponse, ID: p.id, Body: body}.marshal())
	success, ok := p.Verify(frame)
	if !ok || len(success) == 0 {
		t.Fatal("valid account proof refused")
	}
	other, err := s.NewCarrierProof()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := other.Verify(frame); ok {
		t.Fatal("replayed earlier proof accepted")
	}
	wrong, _, _, _ := buildResponse(p.challenge, "bob", "test-only")
	if _, ok := p.Verify(encodeFrame(ProtocolCHAP, cpPacket{Code: chapResponse, ID: p.id, Body: wrong}.marshal())); ok {
		t.Fatal("different account acquired carrier")
	}
	if s.phase != phaseUp || s.username != "alice" {
		t.Fatal("proof changed live PPP state")
	}
}

func TestClientAnswersNetworkPhaseCHAPWithoutRestartingIPCP(t *testing.T) {
	var response []byte
	client := New("alice", "test-only", transportFunc(func(b []byte) error { response = bytes.Clone(b); return nil }), &recordHandler{})
	client.phase, client.peerRequiresAuth, client.authComplete = phaseUp, true, true
	server, _, _ := auditServer(t)
	server.phase, server.username, server.password = phaseUp, "alice", "test-only"
	proof, err := server.NewCarrierProof()
	if err != nil {
		t.Fatal(err)
	}
	client.Receive(proof.Challenge())
	success, ok := proof.Verify(response)
	if !ok {
		t.Fatal("live client did not answer replacement challenge")
	}
	client.Receive(success)
	if client.phase != phaseUp || client.carrierChallenge {
		t.Fatal("carrier proof restarted network negotiation")
	}
}
