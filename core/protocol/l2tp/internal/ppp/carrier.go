package ppp

import (
	"crypto/rand"
	"errors"

	"github.com/alireza0/s-ui/core/protocol/l2tp/internal/mschap"
)

// CarrierProof authenticates a replacement encrypted transport independently
// of the live PPP negotiation. A fresh random challenge prevents replaying an
// earlier successful CHAP response on a different SA. The owner serializes use.
type CarrierProof struct {
	challenge          [mschap.ChallengeLen]byte
	id                 byte
	username, password string
}

func (s *ServerSession) NewCarrierProof() (*CarrierProof, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.phase < phaseIPCP || s.phase == phaseClosed || s.username == "" {
		return nil, errors.New("ppp: carrier proof requires an authenticated account")
	}
	p := &CarrierProof{id: s.nextID(), username: s.username, password: s.password}
	if p.id == s.authID {
		p.id = s.nextID()
	}
	if _, err := rand.Read(p.challenge[:]); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *CarrierProof) Challenge() []byte {
	return encodeFrame(ProtocolCHAP, cpPacket{Code: chapChallenge, ID: p.id,
		Body: buildChallenge(p.challenge, "veepin")}.marshal())
}

// Verify returns a CHAP Success only for this challenge and the original user.
// No live PPP state, routing identity or network device is changed.
func (p *CarrierProof) Verify(frame []byte) ([]byte, bool) {
	protocol, payload, ok := decodeFrame(frame)
	if !ok || protocol != ProtocolCHAP {
		return nil, false
	}
	pkt, ok := parseCP(payload)
	if !ok || pkt.Code != chapResponse || pkt.ID != p.id {
		return nil, false
	}
	peer, nt, user, ok := parseResponse(pkt.Body)
	if !ok || user != p.username || !verifyResponse(p.challenge, peer, user, p.password, nt) {
		return nil, false
	}
	return encodeFrame(ProtocolCHAP, cpPacket{Code: chapSuccess, ID: p.id,
		Body: buildSuccess(p.challenge, peer, user, p.password, nt)}.marshal()), true
}
