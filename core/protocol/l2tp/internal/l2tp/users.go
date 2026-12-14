package l2tp

import (
	"errors"
	"maps"
)

func (c *serverCall) lookupPassword(name string) (string, bool) {
	s := c.control.srv
	s.mu.RLock()
	defer s.mu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	pw, ok := s.cfg.Users[name]
	if !ok || c.draining || c.closed {
		return "", false
	}
	c.authUser, c.authVersion = name, s.revisions[name]
	return pw, true
}

// Each unchanged account retains its generation. Never reuse generations
// when an account is removed and re-created between CHAP and address assignment.
func (s *Server) UpdateUsers(users map[string]string) {
	next := maps.Clone(users)
	s.mu.Lock()
	revisions := make(map[string]uint64, len(next))
	for name, pw := range next {
		if s.cfg.Users[name] == pw {
			revisions[name] = s.revisions[name]
		} else {
			s.revision++
			revisions[name] = s.revision
		}
	}
	old := s.cfg.Users
	s.cfg.Users, s.revisions = next, revisions
	work := s.revokeLocked(func(name string) bool { return old[name] != next[name] })
	s.mu.Unlock()
	finishRevocations(work)
}

func (s *Server) KickUserSessions(user string) int {
	return s.disconnect(func(name string) bool { return name == user })
}

func (s *Server) CloseUserSessions(keep map[string]struct{}) int {
	return s.disconnect(func(name string) bool { _, ok := keep[name]; return !ok })
}

func (s *Server) disconnect(match func(string) bool) int {
	s.mu.Lock()
	work := s.revokeLocked(match)
	s.mu.Unlock()
	finishRevocations(work)
	return len(work)
}

func finishRevocations(work []func()) {
	for _, finish := range work {
		finish()
	}
}

// Only assigned calls have passed CHAP. In-flight proofs are checked by
// assignIP under the same server lock. Leave unrelated sibling calls intact.
func (s *Server) revokeLocked(match func(string) bool) []func() {
	var work []func()
	cause := errors.New("l2tp: user disconnected")
	for _, c := range s.byIP {
		t := c.control
		t.mu.Lock()
		c.mu.Lock()
		if match(c.username) {
			if finish := c.markDrainingLocked(cause); finish != nil {
				t.authRevision++
				t.pendingCarrier = nil
				for _, proofs := range t.provedPeers {
					delete(proofs, c)
				}
				work = append(work, func() { finish(); t.tunnel.CloseCall(c.id, cause) })
			}
		}
		c.mu.Unlock()
		t.mu.Unlock()
	}
	return work
}
