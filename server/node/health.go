package node

import (
	"context"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

const (
	defaultHealthInterval   = 2 * time.Second
	defaultHealthGrace      = 30 * time.Second
	defaultHealthMaxHistory = 150
	defaultHealthMaxAge     = 5 * time.Minute
	topProcessLimit         = 5
)

type hostStaticInfo struct {
	Kernel   string
	OSName   string
	CPUModel string
	CPUCores uint32
}

type healthSnapshot struct {
	health *nodev1.NodeHealth
	detail *nodev1.NodeHealthDetail
	at     time.Time
}

type healthSub struct {
	id     uint64
	detail bool
	ch     chan *nodev1.WatchHealthResponse
}

type healthSubReq struct {
	detail bool
	reply  chan *healthSub
}

type healthGetReq struct {
	reply chan *nodev1.NodeHealth
}

// healthSampler is the single owner of host telemetry sampling and ring-buffer
// history on a node. All delta calculations (CPU, per-core, network, processes)
// happen exclusively inside its actor goroutine.
type healthSampler struct {
	interval   time.Duration
	grace      time.Duration
	maxHistory int
	maxAge     time.Duration
	now        func() time.Time
	sampleFn   func(ctx context.Context, wantDetail bool) (*nodev1.NodeHealth, *nodev1.NodeHealthDetail)

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	subCh   chan healthSubReq
	unsubCh chan uint64
	getCh   chan healthGetReq

	closeOnce sync.Once
}

type healthSamplerConfig struct {
	interval   time.Duration
	grace      time.Duration
	maxHistory int
	maxAge     time.Duration
	now        func() time.Time
	sampleFn   func(ctx context.Context, wantDetail bool) (*nodev1.NodeHealth, *nodev1.NodeHealthDetail)
}

func newHealthSampler(homeDir string) *healthSampler {
	c := newPlatformHealth(homeDir)
	return newHealthSamplerWithConfig(healthSamplerConfig{
		interval:   defaultHealthInterval,
		grace:      defaultHealthGrace,
		maxHistory: defaultHealthMaxHistory,
		maxAge:     defaultHealthMaxAge,
		now:        time.Now,
		sampleFn:   c.sample,
	})
}

func newHealthSamplerWithConfig(cfg healthSamplerConfig) *healthSampler {
	ctx, cancel := context.WithCancel(context.Background())
	s := &healthSampler{
		interval:   cfg.interval,
		grace:      cfg.grace,
		maxHistory: cfg.maxHistory,
		maxAge:     cfg.maxAge,
		now:        cfg.now,
		sampleFn:   cfg.sampleFn,
		ctx:        ctx,
		cancel:     cancel,
		done:       make(chan struct{}),
		subCh:      make(chan healthSubReq),
		unsubCh:    make(chan uint64),
		getCh:      make(chan healthGetReq),
	}
	go s.run()
	return s
}

// Close stops the sampler actor goroutine and closes active subscriber channels.
func (s *healthSampler) Close() {
	s.closeOnce.Do(func() {
		s.cancel()
		<-s.done
	})
}

// Snapshot returns the latest host health, sampling once on demand if idle.
func (s *healthSampler) Snapshot(ctx context.Context) (*nodev1.NodeHealth, error) {
	reply := make(chan *nodev1.NodeHealth, 1)
	select {
	case s.getCh <- healthGetReq{reply: reply}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, context.Canceled
	}
	select {
	case h := <-reply:
		return h, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, context.Canceled
	}
}

// Subscribe registers a stream subscriber and returns its message channel and
// an unsubscribe function that must be called when the stream ends.
func (s *healthSampler) Subscribe(ctx context.Context, detail bool) (<-chan *nodev1.WatchHealthResponse, func(), error) {
	reply := make(chan *healthSub, 1)
	select {
	case s.subCh <- healthSubReq{detail: detail, reply: reply}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case <-s.done:
		return nil, nil, context.Canceled
	}
	select {
	case sub := <-reply:
		var once sync.Once
		unsub := func() {
			once.Do(func() {
				select {
				case s.unsubCh <- sub.id:
				case <-s.done:
				}
			})
		}
		return sub.ch, unsub, nil
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case <-s.done:
		return nil, nil, context.Canceled
	}
}

func (s *healthSampler) run() {
	defer close(s.done)

	var (
		nextID          uint64
		subs            = make(map[uint64]*healthSub)
		history         []*nodev1.NodeHealth
		latest          healthSnapshot
		latestInHistory bool

		ticker     *time.Ticker
		tickC      <-chan time.Time
		graceTimer *time.Timer
		graceC     <-chan time.Time
	)

	stopTicker := func() {
		if ticker != nil {
			ticker.Stop()
			ticker = nil
			tickC = nil
		}
	}
	startTicker := func() {
		if ticker == nil {
			ticker = time.NewTicker(s.interval)
			tickC = ticker.C
		}
	}
	stopGrace := func() {
		if graceTimer != nil {
			if !graceTimer.Stop() {
				select {
				case <-graceTimer.C:
				default:
				}
			}
			graceTimer = nil
			graceC = nil
		}
	}
	defer func() {
		stopTicker()
		stopGrace()
		for _, sub := range subs {
			close(sub.ch)
		}
	}()

	wantAnyDetail := func() bool {
		for _, sub := range subs {
			if sub.detail {
				return true
			}
		}
		return false
	}

	pruneHistory := func(now time.Time) {
		cutoff := now.Add(-s.maxAge)
		keep := 0
		for _, h := range history {
			if h.SampleTime != nil && h.SampleTime.AsTime().Before(cutoff) {
				continue
			}
			history[keep] = h
			keep++
		}
		history = history[:keep]
		if len(history) > s.maxHistory {
			history = history[len(history)-s.maxHistory:]
		}
	}

	doSample := func(wantDetail, recordHistory bool) {
		now := s.now()
		h, d := s.sampleFn(s.ctx, wantDetail)
		if h == nil {
			return
		}
		latest = healthSnapshot{health: h, detail: d, at: now}
		if recordHistory {
			history = append(history, h)
			pruneHistory(now)
			latestInHistory = true
		} else {
			latestInHistory = false
		}
	}

	cloneHistory := func() []*nodev1.NodeHealth {
		pruneHistory(s.now())
		out := make([]*nodev1.NodeHealth, len(history))
		for i, h := range history {
			out[i] = proto.Clone(h).(*nodev1.NodeHealth)
		}
		return out
	}

	deliver := func(sub *healthSub, msg *nodev1.WatchHealthResponse) {
		select {
		case sub.ch <- msg:
		default:
			// Drop stale frame for a slow consumer and queue the newest one.
			select {
			case <-sub.ch:
			default:
			}
			select {
			case sub.ch <- msg:
			default:
			}
		}
	}

	for {
		select {
		case <-s.ctx.Done():
			return

		case req := <-s.getCh:
			now := s.now()
			if latest.health == nil || now.Sub(latest.at) >= s.interval {
				doSample(wantAnyDetail(), false)
			}
			if latest.health != nil {
				req.reply <- proto.Clone(latest.health).(*nodev1.NodeHealth)
			} else {
				req.reply <- nil
			}

		case req := <-s.subCh:
			stopGrace()
			nextID++
			sub := &healthSub{
				id:     nextID,
				detail: req.detail,
				ch:     make(chan *nodev1.WatchHealthResponse, 2),
			}
			subs[sub.id] = sub

			now := s.now()
			wasIdle := ticker == nil
			if latest.health == nil || now.Sub(latest.at) >= s.interval {
				doSample(wantAnyDetail(), true)
			} else if wasIdle && !latestInHistory {
				history = append(history, latest.health)
				pruneHistory(now)
				latestInHistory = true
			}
			startTicker()

			if latest.health != nil {
				msg := &nodev1.WatchHealthResponse{
					Health:  proto.Clone(latest.health).(*nodev1.NodeHealth),
					History: cloneHistory(),
				}
				if sub.detail && latest.detail != nil {
					msg.Detail = proto.Clone(latest.detail).(*nodev1.NodeHealthDetail)
				}
				deliver(sub, msg)
			}
			req.reply <- sub

		case id := <-s.unsubCh:
			if sub, ok := subs[id]; ok {
				delete(subs, id)
				close(sub.ch)
			}
			if len(subs) == 0 && ticker != nil {
				if s.grace == 0 {
					stopTicker()
				} else if graceTimer == nil {
					graceTimer = time.NewTimer(s.grace)
					graceC = graceTimer.C
				}
			}

		case <-graceC:
			graceTimer = nil
			graceC = nil
			if len(subs) == 0 {
				stopTicker()
			}

		case <-tickC:
			doSample(wantAnyDetail(), true)
			if latest.health == nil || len(subs) == 0 {
				continue
			}
			for _, sub := range subs {
				msg := &nodev1.WatchHealthResponse{
					Health: proto.Clone(latest.health).(*nodev1.NodeHealth),
				}
				if sub.detail && latest.detail != nil {
					msg.Detail = proto.Clone(latest.detail).(*nodev1.NodeHealthDetail)
				}
				deliver(sub, msg)
			}
		}
	}
}
