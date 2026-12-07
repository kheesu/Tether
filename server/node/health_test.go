package node

import (
	"context"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestParseLinuxProcStat(t *testing.T) {
	sample := `cpu  100 10 50 800 40 0 0 0 0 0
cpu0 60 5 25 400 10 0 0 0 0 0
cpu1 40 5 25 400 30 0 0 0 0 0
intr 12345
`
	total, cores, ok := parseLinuxProcStat(sample)
	if !ok {
		t.Fatal("expected ok")
	}
	if total.total != 1000 || total.idle != 840 {
		t.Fatalf("unexpected total: %+v", total)
	}
	if len(cores) != 2 {
		t.Fatalf("expected 2 cores, got %d", len(cores))
	}
	if cores[0].total != 500 || cores[0].idle != 410 {
		t.Fatalf("unexpected cpu0: %+v", cores[0])
	}
	next := cpuTimes{total: 1200, idle: 940}
	got := cpuDeltaPercent(total, next)
	if math.Abs(got-50.0) > 1e-6 {
		t.Fatalf("expected 50%%, got %v", got)
	}
}

func TestParseLinuxMeminfo(t *testing.T) {
	sample := `MemTotal:       8192000 kB
MemFree:        1024000 kB
MemAvailable:   3670016 kB
Buffers:          47308 kB
Cached:         2500000 kB
SReclaimable:    331155 kB
SwapTotal:      4194304 kB
SwapFree:       3618816 kB
`
	m := parseLinuxMeminfo(sample)
	if m.total != 8192000*1024 {
		t.Fatalf("total=%d", m.total)
	}
	if m.available != 3670016*1024 {
		t.Fatalf("available=%d", m.available)
	}
	if m.used != (8192000-3670016)*1024 {
		t.Fatalf("used=%d", m.used)
	}
	if m.buffers != 47308*1024 {
		t.Fatalf("buffers=%d", m.buffers)
	}
	if m.cached != (2500000+331155)*1024 {
		t.Fatalf("cached=%d", m.cached)
	}
	if m.swapTotal != 4194304*1024 || m.swapUsed != (4194304-3618816)*1024 {
		t.Fatalf("swap=%d/%d", m.swapUsed, m.swapTotal)
	}
}

func TestParseLinuxProcPIDStatSpacesAndParens(t *testing.T) {
	cases := []struct {
		name      string
		line      string
		wantComm  string
		wantTicks uint64
		wantRSS   int64
	}{
		{
			name:      "simple",
			line:      "42 (claude) S 1 42 42 0 -1 4194304 100 0 0 0 120 30 0 0 20 0 1 0 1000 100000 512 18446744073709551615",
			wantComm:  "claude",
			wantTicks: 150,
			wantRSS:   512,
		},
		{
			name:      "spaces and nested parens",
			line:      "9876 (Web Content (helper 2)) R 1 9876 9876 0 -1 4194304 10 0 0 0 400 85 0 0 20 0 4 0 2000 500000 2048 18446744073709551615",
			wantComm:  "Web Content (helper 2)",
			wantTicks: 485,
			wantRSS:   2048,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			comm, ticks, rss, ok := parseLinuxProcPIDStat(tc.line)
			if !ok {
				t.Fatal("expected ok")
			}
			if comm != tc.wantComm || ticks != tc.wantTicks || rss != tc.wantRSS {
				t.Fatalf("got (%q, %d, %d), want (%q, %d, %d)", comm, ticks, rss, tc.wantComm, tc.wantTicks, tc.wantRSS)
			}
		})
	}
}

func TestParseLinuxNetDevAndMounts(t *testing.T) {
	netData := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 9999999   1000    0    0    0     0          0         0  9999999   1000    0    0    0     0       0          0
  eth0: 1048576   1200    0    0    0     0          0         0  2097152   2400    0    0    0     0       0          0
veth1a:  500000    100    0    0    0     0          0         0   500000    100    0    0    0     0       0          0
  eth1:       0      0    0    0    0     0          0         0        0      0    0    0    0     0       0          0
`
	ifaces := parseLinuxNetDev(netData)
	if len(ifaces) != 1 || ifaces["eth0"].rxBytes != 1048576 || ifaces["eth0"].txBytes != 2097152 {
		t.Fatalf("unexpected net dev: %+v", ifaces)
	}

	mountsData := `proc /proc proc rw 0 0
tmpfs /run tmpfs rw 0 0
/dev/sda1 / ext4 rw 0 0
/dev/sda1 /var/lib/bind ext4 rw 0 0
/dev/sdb1 /mnt/data\040disk xfs rw 0 0
overlay /var/lib/docker/overlay2/abc/merged overlay rw 0 0
`
	mounts := parseLinuxMounts(mountsData)
	if len(mounts) != 2 {
		t.Fatalf("expected 2 mounts, got %+v", mounts)
	}
	if mounts[0].mount != "/" || mounts[1].mount != "/mnt/data disk" {
		t.Fatalf("unexpected mounts: %+v", mounts)
	}
}

func TestParseDarwinFixtures(t *testing.T) {
	vmStat := `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                               100000.
Pages active:                             300000.
Pages inactive:                           200000.
Pages speculative:                         10000.
Pages wired down:                         150000.
Pages purgeable:                           20000.
File-backed pages:                        180000.
Pages occupied by compressor:              50000.
`
	total := uint64(24) << 30
	used, avail, cached, ok := parseDarwinVMStat(vmStat, total)
	if !ok {
		t.Fatal("expected vm_stat ok")
	}
	wantUsed := uint64((300000+200000-180000)+150000+50000) * 16384
	wantCached := uint64(180000+20000) * 16384
	if used != wantUsed || avail != total-wantUsed || cached != wantCached {
		t.Fatalf("got used=%d avail=%d cached=%d", used, avail, cached)
	}

	netstat := `Name       Mtu   Network       Address            Ipkts Ierrs     Ibytes    Opkts Oerrs     Obytes  Coll
lo0        16384 <Link#1>                        100000     0   50000000   100000     0   50000000     0
en0        1500  <Link#6>      aa:bb:cc:dd:ee:ff 500000     0  800000000   400000     0  300000000     0
en0        1500  192.168.1/24  192.168.1.10      500000     0  800000000   400000     0  300000000     0
utun3      1280  <Link#18>                        20000     0   12000000    15000     0    8000000     0
awdl0      1500  <Link#12>     11:22:33:44:55:66    100     0       5000      100     0       5000     0
`
	nets := parseDarwinNetstat(netstat)
	if len(nets) != 2 {
		t.Fatalf("expected 2 interfaces (en0, utun3), got %+v", nets)
	}
	if nets["en0"].rxBytes != 800000000 || nets["en0"].txBytes != 300000000 {
		t.Fatalf("unexpected en0: %+v", nets["en0"])
	}
	if nets["utun3"].rxBytes != 12000000 || nets["utun3"].txBytes != 8000000 {
		t.Fatalf("unexpected utun3 (no Address col): %+v", nets["utun3"])
	}

	psOut := ` 20.0  204800 /Applications/Visual Studio Code.app/Contents/MacOS/Electron Helper (Renderer)
 10.0  102400 /Applications/Visual Studio Code.app/Contents/MacOS/Electron Helper (Renderer)
  4.0  524288 /usr/local/bin/claude
  0.0   16384 /sbin/launchd
`
	totalCPU, count, procs := parseDarwinPS(psOut, 4)
	if count != 4 {
		t.Fatalf("count=%d, want 4", count)
	}
	if math.Abs(totalCPU-8.5) > 1e-6 {
		t.Fatalf("totalCPU=%v, want 8.5", totalCPU)
	}
	topCPU, topMem := aggregateTopProcesses(procs, 3)
	if len(topCPU) != 2 || topCPU[0].Name != "Electron Helper (Renderer)" || topCPU[0].Count != 2 {
		t.Fatalf("unexpected topCPU: %+v", topCPU)
	}
	if math.Abs(topCPU[0].CpuPercent-7.5) > 1e-6 {
		t.Fatalf("topCPU[0].CpuPercent=%v, want 7.5", topCPU[0].CpuPercent)
	}
	if len(topMem) != 3 || topMem[0].Name != "claude" || topMem[0].RssBytes != 524288*1024 {
		t.Fatalf("unexpected topMem: %+v", topMem)
	}

	if d, keep := filterDarwinMount("/System/Volumes/Data", "apfs"); !keep || d != "/" {
		t.Fatalf("expected Data -> /, got (%q, %v)", d, keep)
	}
	if _, keep := filterDarwinMount("/System/Volumes/Preboot", "apfs"); keep {
		t.Fatal("expected Preboot filtered")
	}
	if _, keep := filterDarwinMount("/", "apfs"); keep {
		t.Fatal("expected sealed root snapshot filtered")
	}
	if d, keep := filterDarwinMount("/Volumes/External", "apfs"); !keep || d != "/Volumes/External" {
		t.Fatalf("expected external volume kept, got (%q, %v)", d, keep)
	}
}

func TestHealthSamplerLifecycle(t *testing.T) {
	var samples atomic.Int32
	var detailSamples atomic.Int32

	s := newHealthSamplerWithConfig(healthSamplerConfig{
		interval:   25 * time.Millisecond,
		grace:      80 * time.Millisecond,
		maxHistory: 10,
		maxAge:     time.Minute,
		now:        time.Now,
		sampleFn: func(_ context.Context, wantDetail bool) (*nodev1.NodeHealth, *nodev1.NodeHealthDetail) {
			n := samples.Add(1)
			h := &nodev1.NodeHealth{
				CpuPercent: float64(n),
				SampleTime: timestamppb.Now(),
			}
			if wantDetail {
				detailSamples.Add(1)
				return h, &nodev1.NodeHealthDetail{
					Disks: []*nodev1.DiskUsage{{Mount: "/", TotalBytes: 100, UsedBytes: uint64(n)}},
				}
			}
			return h, nil
		},
	})
	defer s.Close()

	// Idle before first subscriber.
	time.Sleep(40 * time.Millisecond)
	if got := samples.Load(); got != 0 {
		t.Fatalf("expected 0 samples while idle, got %d", got)
	}

	// First subscriber triggers immediate sample and receives history ending with health.
	ch1, unsub1, err := s.Subscribe(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	first := <-ch1
	if len(first.History) != 1 || first.Health == nil || first.Detail != nil {
		t.Fatalf("unexpected first message: %+v", first)
	}
	if first.History[0].CpuPercent != first.Health.CpuPercent {
		t.Fatalf("history tail mismatch: %+v vs %+v", first.History[0], first.Health)
	}

	// Wait for at least one incremental tick (history must be empty).
	second := <-ch1
	if len(second.History) != 0 || second.Health == nil || second.Health.CpuPercent <= first.Health.CpuPercent {
		t.Fatalf("unexpected second message: %+v", second)
	}

	// Detail subscriber reuses the recent sample without immediately resampling,
	// and receives detail on the next tick.
	ch2, unsub2, err := s.Subscribe(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	dInit := <-ch2
	if len(dInit.History) < 2 {
		t.Fatalf("expected history replay (>=2), got %d", len(dInit.History))
	}
	dMsg := dInit
	if dMsg.Detail == nil {
		dMsg = <-ch2
	}
	if dMsg.Detail == nil || len(dMsg.Detail.Disks) != 1 {
		t.Fatalf("expected detail payload by next tick, got %+v", dMsg)
	}

	// Unsubscribe all: sampler stays active during grace, then stops.
	unsub1()
	unsub2()
	time.Sleep(150 * time.Millisecond) // past 80ms grace
	stoppedAt := samples.Load()
	time.Sleep(70 * time.Millisecond)
	if after := samples.Load(); after != stoppedAt {
		t.Fatalf("expected sampler to stop after grace, samples grew %d -> %d", stoppedAt, after)
	}

	// Resubscribing replays buffered history.
	ch3, unsub3, err := s.Subscribe(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub3()
	replay := <-ch3
	if len(replay.History) < 3 {
		t.Fatalf("expected replayed history (>=3), got %d", len(replay.History))
	}

	// Concurrent Snapshot calls remain race-free.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := s.Snapshot(context.Background()); err != nil {
				t.Errorf("Snapshot failed: %v", err)
			}
		})
	}
	wg.Wait()
	if detailSamples.Load() == 0 {
		t.Fatal("expected detail samples to have been recorded")
	}
}

func TestHealthSamplerIdleSnapshotDoesNotPolluteHistory(t *testing.T) {
	t.Run("stale before subscribe", func(t *testing.T) {
		var mu sync.Mutex
		curTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		now := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return curTime
		}
		advance := func(d time.Duration) {
			mu.Lock()
			curTime = curTime.Add(d)
			mu.Unlock()
		}

		var samples atomic.Int32
		s := newHealthSamplerWithConfig(healthSamplerConfig{
			interval:   2 * time.Second,
			grace:      30 * time.Second,
			maxHistory: 150,
			maxAge:     5 * time.Minute,
			now:        now,
			sampleFn: func(_ context.Context, _ bool) (*nodev1.NodeHealth, *nodev1.NodeHealthDetail) {
				n := samples.Add(1)
				return &nodev1.NodeHealth{
					CpuPercent: float64(n),
					SampleTime: timestamppb.New(now()),
				}, nil
			},
		})
		defer s.Close()

		// Simulate sidebar 30s GetHealth polling while no stream is subscribed.
		for i := range 3 {
			if i > 0 {
				advance(30 * time.Second)
			}
			if _, err := s.Snapshot(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		if got := samples.Load(); got != 3 {
			t.Fatalf("expected 3 idle snapshots, got %d", got)
		}

		// Subscribe 10s later: history must contain only the new subscribe sample,
		// not the 30s-spaced idle snapshots.
		advance(10 * time.Second)
		ch, unsub, err := s.Subscribe(context.Background(), false)
		if err != nil {
			t.Fatal(err)
		}
		defer unsub()
		first := <-ch
		if len(first.History) != 1 {
			t.Fatalf("expected 1 point in history (no idle snapshots), got %d", len(first.History))
		}
		if first.History[0].CpuPercent != 4 || first.Health.CpuPercent != 4 {
			t.Fatalf("expected sample #4, got health=%v history[0]=%v", first.Health.CpuPercent, first.History[0].CpuPercent)
		}
	})

	t.Run("fresh before subscribe", func(t *testing.T) {
		var mu sync.Mutex
		curTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		now := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return curTime
		}
		advance := func(d time.Duration) {
			mu.Lock()
			curTime = curTime.Add(d)
			mu.Unlock()
		}

		var samples atomic.Int32
		s := newHealthSamplerWithConfig(healthSamplerConfig{
			interval:   2 * time.Second,
			grace:      30 * time.Second,
			maxHistory: 150,
			maxAge:     5 * time.Minute,
			now:        now,
			sampleFn: func(_ context.Context, _ bool) (*nodev1.NodeHealth, *nodev1.NodeHealthDetail) {
				n := samples.Add(1)
				return &nodev1.NodeHealth{
					CpuPercent: float64(n),
					SampleTime: timestamppb.New(now()),
				}, nil
			},
		})
		defer s.Close()

		for i := range 3 {
			if i > 0 {
				advance(30 * time.Second)
			}
			if _, err := s.Snapshot(context.Background()); err != nil {
				t.Fatal(err)
			}
		}

		// Subscribe 500ms (< interval) after the last idle Snapshot: must reuse
		// latest without resampling, and seed history with only that single point.
		advance(500 * time.Millisecond)
		ch, unsub, err := s.Subscribe(context.Background(), true)
		if err != nil {
			t.Fatal(err)
		}
		defer unsub()
		first := <-ch
		if got := samples.Load(); got != 3 {
			t.Fatalf("expected no immediate resample (3), got %d", got)
		}
		if len(first.History) != 1 || first.History[0].CpuPercent != 3 {
			t.Fatalf("expected history=[#3], got %+v", first.History)
		}
		if first.Detail != nil {
			t.Fatalf("expected nil detail on reused light sample, got %+v", first.Detail)
		}
	})
}

func TestHealthSamplerDetailSubWaitsForNextTick(t *testing.T) {
	var samples atomic.Int32
	var detailSamples atomic.Int32

	s := newHealthSamplerWithConfig(healthSamplerConfig{
		interval:   60 * time.Millisecond,
		grace:      time.Second,
		maxHistory: 20,
		maxAge:     time.Minute,
		now:        time.Now,
		sampleFn: func(_ context.Context, wantDetail bool) (*nodev1.NodeHealth, *nodev1.NodeHealthDetail) {
			n := samples.Add(1)
			h := &nodev1.NodeHealth{
				CpuPercent: float64(n),
				SampleTime: timestamppb.Now(),
			}
			if wantDetail {
				detailSamples.Add(1)
				return h, &nodev1.NodeHealthDetail{
					Disks: []*nodev1.DiskUsage{{Mount: "/", TotalBytes: 100}},
				}
			}
			return h, nil
		},
	})
	defer s.Close()

	// Non-detail subscriber triggers sample #1.
	ch1, unsub1, err := s.Subscribe(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub1()
	<-ch1

	// Immediately attach a detail subscriber within the same interval:
	// must NOT trigger an immediate resample or add an extra history point.
	ch2, unsub2, err := s.Subscribe(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub2()

	initMsg := <-ch2
	if got := samples.Load(); got != 1 {
		t.Fatalf("expected detail sub not to trigger immediate resample (samples=1), got %d", got)
	}
	if got := detailSamples.Load(); got != 0 {
		t.Fatalf("expected 0 detail samples before next tick, got %d", got)
	}
	if initMsg.Detail != nil {
		t.Fatalf("expected nil detail on initial frame, got %+v", initMsg.Detail)
	}
	if len(initMsg.History) != 1 {
		t.Fatalf("expected 1 point in history, got %d", len(initMsg.History))
	}

	// Next tick includes detail.
	tickMsg := <-ch2
	if tickMsg.Detail == nil || len(tickMsg.Detail.Disks) != 1 {
		t.Fatalf("expected detail on next tick, got %+v", tickMsg)
	}
	if detailSamples.Load() == 0 {
		t.Fatal("expected detail sample on next tick")
	}
}

func TestPlatformSampleProcessCountWithoutDetail(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("unsupported OS")
	}
	c := newPlatformHealth("")
	h, d := c.sample(context.Background(), false)
	if d != nil {
		t.Fatalf("expected nil detail when wantDetail=false, got %+v", d)
	}
	if h == nil || h.ProcessCount == 0 {
		t.Fatalf("expected non-zero ProcessCount even when wantDetail=false, got %+v", h)
	}
}
