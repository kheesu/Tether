package main

import (
	"sync"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// scheduler holds, per session stopped by a usage limit, when to resume it.
// It learns sessions from observe and sync, and calls send from a timer.
type scheduler struct {
	// delay is added to the reset time; retry is the wait when the reset is
	// unknown or the limit was still reached after a resume (0: give up).
	delay, retry time.Duration
	now          func() time.Time
	send         func(session string)

	mu      sync.Mutex
	pending map[string]*pending
	// tried is when each session was last resumed, until a turn of it
	// ends well.
	tried map[string]time.Time
}

type pending struct {
	reset time.Time // the session's UsageLimit.reset_time, zero when unknown
	at    time.Time
	timer *time.Timer
}

func newScheduler(delay, retry time.Duration, send func(string)) *scheduler {
	return &scheduler{delay: delay, retry: retry, now: time.Now, send: send, pending: map[string]*pending{}, tried: map[string]time.Time{}}
}

// sync replaces what the scheduler knows with sessions, e.g. after the
// event stream was reconnected.
func (s *scheduler) sync(sessions []*nodev1.Session) {
	seen := map[string]bool{}
	for _, sess := range sessions {
		seen[sess.Name] = true
		s.observe(sess)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for name := range s.pending {
		if !seen[name] {
			s.cancelLocked(name)
		}
	}
	for name := range s.tried {
		if !seen[name] {
			delete(s.tried, name)
		}
	}
}

// observe takes in a session's current state.
func (s *scheduler) observe(sess *nodev1.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := sess.Name
	if sess.State == nodev1.SessionState_SESSION_STATE_IDLE {
		delete(s.tried, name)
	}
	if sess.State != nodev1.SessionState_SESSION_STATE_FAILED || sess.UsageLimit == nil {
		s.cancelLocked(name)
		return
	}
	var reset time.Time
	if rt := sess.UsageLimit.ResetTime; rt != nil {
		reset = rt.AsTime()
	}
	if p, ok := s.pending[name]; ok && p.reset.Equal(reset) {
		return
	}
	s.cancelLocked(name)
	at, ok := s.when(name, reset)
	if !ok {
		return
	}
	p := &pending{reset: reset, at: at}
	p.timer = time.AfterFunc(at.Sub(s.now()), func() { s.fire(name, p) })
	s.pending[name] = p
}

// remove forgets a deleted session.
func (s *scheduler) remove(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelLocked(name)
	delete(s.tried, name)
}

// when is when to resume a session whose limit resets at reset (zero when
// unknown). ok is false when it should not be resumed.
func (s *scheduler) when(name string, reset time.Time) (at time.Time, ok bool) {
	if !reset.IsZero() {
		at = reset.Add(s.delay)
	}
	last, retried := s.tried[name]
	if !retried && !at.IsZero() {
		return at, true
	}
	// The reset is unknown, or a resume already ran into the limit again.
	if s.retry == 0 {
		return at, retried && at.After(last)
	}
	floor := s.now().Add(s.retry)
	if retried {
		floor = last.Add(s.retry)
	}
	if at.Before(floor) {
		at = floor
	}
	return at, true
}

func (s *scheduler) fire(name string, p *pending) {
	s.mu.Lock()
	if s.pending[name] != p {
		s.mu.Unlock()
		return
	}
	delete(s.pending, name)
	s.tried[name] = s.now()
	s.mu.Unlock()
	s.send(name)
}

func (s *scheduler) cancelLocked(name string) {
	if p, ok := s.pending[name]; ok {
		p.timer.Stop()
		delete(s.pending, name)
	}
}

// next is when the session will be resumed, for tests.
func (s *scheduler) next(name string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pending[name]
	if !ok {
		return time.Time{}, false
	}
	return p.at, true
}
