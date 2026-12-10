package main

import (
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const name = "sessions/s1"

func limited(reset time.Time) *nodev1.Session {
	lim := &nodev1.UsageLimit{}
	if !reset.IsZero() {
		lim.ResetTime = timestamppb.New(reset)
	}
	return &nodev1.Session{Name: name, State: nodev1.SessionState_SESSION_STATE_FAILED, UsageLimit: lim}
}

func state(st nodev1.SessionState) *nodev1.Session {
	return &nodev1.Session{Name: name, State: st}
}

// newTest returns a scheduler whose clock reads now and whose sends land
// on the returned channel.
func newTest(t *testing.T, delay, retry time.Duration) (*scheduler, chan string, *time.Time) {
	t.Helper()
	sent := make(chan string, 4)
	now := time.Now()
	s := newScheduler(delay, retry, func(n string) { sent <- n })
	s.now = func() time.Time { return now }
	return s, sent, &now
}

func TestResumesAfterReset(t *testing.T) {
	s, sent, now := newTest(t, 50*time.Millisecond, time.Hour)
	s.observe(limited(*now))
	if at, ok := s.next(name); !ok || !at.Equal(now.Add(50*time.Millisecond)) {
		t.Fatalf("next = %v, %v; want reset + delay", at, ok)
	}
	// Repeated changes of the same limit keep the timer.
	s.observe(limited(*now))
	select {
	case got := <-sent:
		if got != name {
			t.Fatalf("sent to %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not resumed")
	}
	if _, ok := s.next(name); ok {
		t.Fatal("still pending after sending")
	}
}

func TestCancelledWhenSessionMovesOn(t *testing.T) {
	for _, tc := range []struct {
		what string
		do   func(*scheduler)
	}{
		{"user sent a message", func(s *scheduler) { s.observe(state(nodev1.SessionState_SESSION_STATE_RUNNING)) }},
		{"failed otherwise", func(s *scheduler) { s.observe(state(nodev1.SessionState_SESSION_STATE_FAILED)) }},
		{"removed", func(s *scheduler) { s.remove(name) }},
		{"gone after reconnect", func(s *scheduler) { s.sync(nil) }},
	} {
		s, _, now := newTest(t, 0, time.Hour)
		s.observe(limited(now.Add(time.Hour)))
		tc.do(s)
		if _, ok := s.next(name); ok {
			t.Errorf("%s: still pending", tc.what)
		}
	}
}

func TestRetryWhenResetUnknown(t *testing.T) {
	s, _, now := newTest(t, time.Minute, 30*time.Minute)
	s.observe(limited(time.Time{}))
	if at, ok := s.next(name); !ok || !at.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("next = %v, %v; want now + retry", at, ok)
	}

	s, _, _ = newTest(t, time.Minute, 0)
	s.observe(limited(time.Time{}))
	if _, ok := s.next(name); ok {
		t.Fatal("pending with retries off and no reset")
	}
}

// After a resume ran into the limit again, the next one waits at least the
// retry, so a stale reset time doesn't resume it in a loop.
func TestBacksOffAfterFailedResume(t *testing.T) {
	s, _, now := newTest(t, 0, 30*time.Minute)
	reset := now.Add(-time.Minute)
	s.tried[name] = *now
	s.observe(limited(reset))
	if at, ok := s.next(name); !ok || !at.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("next = %v, %v; want last try + retry", at, ok)
	}
	// A later reset than that wins.
	later := now.Add(2 * time.Hour)
	s.observe(limited(later))
	if at, _ := s.next(name); !at.Equal(later) {
		t.Fatalf("next = %v; want %v", at, later)
	}
	// A turn that ends well forgets the try.
	s.observe(state(nodev1.SessionState_SESSION_STATE_IDLE))
	s.observe(limited(reset))
	if at, _ := s.next(name); !at.Equal(reset) {
		t.Fatalf("next = %v; want the reset again", at)
	}

	// With retries off, it gives up unless the reset moved past the try.
	s, _, now = newTest(t, 0, 0)
	s.tried[name] = *now
	s.observe(limited(now.Add(-time.Minute)))
	if _, ok := s.next(name); ok {
		t.Fatal("resumed again with retries off")
	}
	s.observe(limited(now.Add(time.Hour)))
	if _, ok := s.next(name); !ok {
		t.Fatal("not resumed at a later reset")
	}
}
