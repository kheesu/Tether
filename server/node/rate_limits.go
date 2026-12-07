package node

import (
	"cmp"
	"context"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver"
	"github.com/1molchuan/trizano/server/node/session"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const rateLimitReadTimeout = 20 * time.Second

type rateLimitSource interface {
	RateLimitDrivers() []session.RateLimitDriver
	RateLimitDriver(id string) driver.RateLimitReader
}

type rateLimitFlight struct {
	reader  driver.RateLimitReader
	done    chan struct{}
	requeue bool
}

// rateLimits owns each agent's most recently learned account rate limits.
// Every state mutation runs on its single actor goroutine; it never polls.
type rateLimits struct {
	src     rateLimitSource
	publish func(*nodev1.Event)

	ctx    context.Context
	cancel context.CancelFunc
	ops    chan func()
	done   chan struct{}
	wg     sync.WaitGroup

	// Owned by the actor goroutine.
	current  map[string]*nodev1.AgentRateLimits
	inFlight map[string]*rateLimitFlight
}

func newRateLimits(src rateLimitSource, publish func(*nodev1.Event)) *rateLimits {
	ctx, cancel := context.WithCancel(context.Background())
	r := &rateLimits{
		src:      src,
		publish:  publish,
		ctx:      ctx,
		cancel:   cancel,
		ops:      make(chan func(), 64),
		done:     make(chan struct{}),
		current:  make(map[string]*nodev1.AgentRateLimits),
		inFlight: make(map[string]*rateLimitFlight),
	}
	go r.run()
	r.post(func() {
		for _, d := range r.src.RateLimitDrivers() {
			r.startRead(d.ID, d.Reader)
		}
	})
	return r
}

func (r *rateLimits) run() {
	defer close(r.done)
	for {
		select {
		case fn := <-r.ops:
			fn()
		case <-r.ctx.Done():
			return
		}
	}
}

func (r *rateLimits) Close() {
	r.cancel()
	<-r.done
	r.wg.Wait()
}

func (r *rateLimits) post(fn func()) {
	select {
	case r.ops <- fn:
	case <-r.ctx.Done():
	}
}

func (r *rateLimits) do(ctx context.Context, fn func()) error {
	reply := make(chan struct{})
	op := func() {
		fn()
		close(reply)
	}
	select {
	case r.ops <- op:
	case <-r.ctx.Done():
		return connect.NewError(connect.CodeUnavailable, l10n.T("The node is shutting down"))
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-reply:
		return nil
	case <-r.ctx.Done():
		return connect.NewError(connect.CodeUnavailable, l10n.T("The node is shutting down"))
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Get returns the latest rate limits for every available agent that reports
// them. When refresh is true, it queries each agent first and waits for the
// reads to settle.
func (r *rateLimits) Get(ctx context.Context, refresh bool) ([]*nodev1.AgentRateLimits, error) {
	if refresh {
		var waits []<-chan struct{}
		err := r.do(ctx, func() {
			for _, d := range r.src.RateLimitDrivers() {
				waits = append(waits, r.startRead(d.ID, d.Reader).done)
			}
		})
		if err != nil {
			return nil, err
		}
		for _, ch := range waits {
			select {
			case <-ch:
			case <-r.ctx.Done():
				return nil, connect.NewError(connect.CodeUnavailable, l10n.T("The node is shutting down"))
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	var out []*nodev1.AgentRateLimits
	err := r.do(ctx, func() {
		for _, d := range r.src.RateLimitDrivers() {
			if cur := r.current[d.ID]; cur != nil {
				out = append(out, proto.Clone(cur).(*nodev1.AgentRateLimits))
			}
		}
	})
	return out, err
}

// Observe merges a passive rate-limit update from a running session into the
// agent's latest snapshot.
func (r *rateLimits) Observe(agent string, partial *nodev1.AgentRateLimits) {
	clone := proto.Clone(partial).(*nodev1.AgentRateLimits)
	r.post(func() {
		if r.src.RateLimitDriver(agent) == nil {
			return
		}
		prev := r.current[agent]
		next := mergeRateLimits(agent, prev, clone)
		r.set(agent, prev, next)
	})
}

// OnTurnEnd schedules an active read after a session's turn completes.
func (r *rateLimits) OnTurnEnd(agent string) {
	r.post(func() {
		reader := r.src.RateLimitDriver(agent)
		if reader == nil {
			return
		}
		if f := r.inFlight[agent]; f != nil && f.reader == reader {
			f.requeue = true
			return
		}
		r.startRead(agent, reader)
	})
}

// RefreshAgent starts an active read for agent, e.g. after settings changed
// its CLI command or re-enabled it.
func (r *rateLimits) RefreshAgent(agent string) {
	r.post(func() {
		reader := r.src.RateLimitDriver(agent)
		if reader == nil {
			delete(r.current, agent)
			return
		}
		r.startRead(agent, reader)
	})
}

func (r *rateLimits) startRead(id string, reader driver.RateLimitReader) *rateLimitFlight {
	if f := r.inFlight[id]; f != nil && f.reader == reader {
		return f
	}
	f := &rateLimitFlight{reader: reader, done: make(chan struct{})}
	r.inFlight[id] = f
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		readCtx, cancel := context.WithTimeout(r.ctx, rateLimitReadTimeout)
		lim, err := reader.ReadRateLimits(readCtx)
		cancel()
		r.post(func() {
			defer close(f.done)
			if r.inFlight[id] != f {
				return
			}
			delete(r.inFlight, id)
			if r.src.RateLimitDriver(id) != reader {
				return
			}
			prev := r.current[id]
			var next *nodev1.AgentRateLimits
			if err != nil {
				if prev != nil {
					next = proto.Clone(prev).(*nodev1.AgentRateLimits)
				} else {
					next = &nodev1.AgentRateLimits{Agent: id}
				}
				next.Status = nodev1.RateLimitStatus_RATE_LIMIT_STATUS_ERROR
				next.Error = err.Error()
			} else {
				next = proto.Clone(lim).(*nodev1.AgentRateLimits)
				next.Agent = id
				if next.UpdateTime == nil {
					next.UpdateTime = timestamppb.Now()
				}
			}
			r.set(id, prev, next)
			if f.requeue {
				r.startRead(id, reader)
			}
		})
	}()
	return f
}

func (r *rateLimits) set(agent string, prev, next *nodev1.AgentRateLimits) {
	r.current[agent] = next
	if !sameRateLimits(prev, next) {
		r.publish(&nodev1.Event{
			Kind: &nodev1.Event_RateLimits{
				RateLimits: &nodev1.RateLimitsChanged{
					Limits: proto.Clone(next).(*nodev1.AgentRateLimits),
				},
			},
		})
	}
}

func mergeRateLimits(agent string, prev, partial *nodev1.AgentRateLimits) *nodev1.AgentRateLimits {
	var base *nodev1.AgentRateLimits
	if prev != nil {
		base = proto.Clone(prev).(*nodev1.AgentRateLimits)
	} else {
		base = &nodev1.AgentRateLimits{Agent: agent}
	}
	base.Agent = agent
	base.Status = nodev1.RateLimitStatus_RATE_LIMIT_STATUS_OK
	base.Error = ""
	if partial.UpdateTime != nil {
		base.UpdateTime = partial.UpdateTime
	} else {
		base.UpdateTime = timestamppb.Now()
	}
	if partial.AccountKey != "" {
		base.AccountKey = partial.AccountKey
	}
	if partial.Plan != "" {
		base.Plan = partial.Plan
	}
	if partial.AccountLabel != "" {
		base.AccountLabel = partial.AccountLabel
	} else if base.AccountLabel == "" {
		base.AccountLabel = cmp.Or(base.AccountKey, base.Plan)
	}
	if partial.Credits != nil {
		base.Credits = proto.Clone(partial.Credits).(*nodev1.RateLimitCredits)
	}
	for _, w := range partial.Windows {
		replaced := false
		for i, cur := range base.Windows {
			if cur.Id == w.Id {
				nw := proto.Clone(w).(*nodev1.RateLimitWindow)
				if nw.Name == "" {
					nw.Name = cur.Name
				}
				if nw.WindowMinutes == 0 {
					nw.WindowMinutes = cur.WindowMinutes
				}
				base.Windows[i] = nw
				replaced = true
				break
			}
		}
		if !replaced {
			base.Windows = append(base.Windows, proto.Clone(w).(*nodev1.RateLimitWindow))
		}
	}
	return base
}

func sameRateLimits(a, b *nodev1.AgentRateLimits) bool {
	if a == nil || b == nil {
		return a == b
	}
	ac := proto.Clone(a).(*nodev1.AgentRateLimits)
	bc := proto.Clone(b).(*nodev1.AgentRateLimits)
	ac.UpdateTime = nil
	bc.UpdateTime = nil
	return proto.Equal(ac, bc)
}
