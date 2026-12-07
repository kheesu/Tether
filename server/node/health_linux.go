//go:build linux

package node

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func readStaticInfo() hostStaticInfo {
	info := hostStaticInfo{CPUCores: uint32(runtime.NumCPU())}
	var u unix.Utsname
	if unix.Uname(&u) == nil {
		sys := unix.ByteSliceToString(u.Sysname[:])
		rel := unix.ByteSliceToString(u.Release[:])
		info.Kernel = strings.TrimSpace(sys + " " + rel)
	}
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		info.OSName = parseLinuxOSRelease(string(data))
	}
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		info.CPUModel = parseLinuxCPUModel(string(data))
	}
	return info
}

type platformHealth struct {
	homeDir       string
	pageSize      uint64
	prevCPU       cpuTimes
	prevCores     []cpuTimes
	prevNet       map[string]netCounters
	prevNetAt     time.Time
	prevProcTicks map[int]uint64
	prevProcTotal uint64
}

func newPlatformHealth(homeDir string) *platformHealth {
	ps := os.Getpagesize()
	if ps <= 0 {
		ps = 4096
	}
	return &platformHealth{
		homeDir:  homeDir,
		pageSize: uint64(ps),
	}
}

func (p *platformHealth) sample(_ context.Context, wantDetail bool) (*nodev1.NodeHealth, *nodev1.NodeHealthDetail) {
	now := time.Now()
	h := &nodev1.NodeHealth{SampleTime: timestamppb.New(now)}
	var dTotalCPU uint64

	// Aggregate and per-core CPU from /proc/stat.
	if data, err := os.ReadFile("/proc/stat"); err == nil {
		if total, cores, ok := parseLinuxProcStat(string(data)); ok {
			if p.prevCPU.total > 0 && total.total > p.prevCPU.total {
				dTotalCPU = total.total - p.prevCPU.total
			}
			h.CpuPercent = cpuDeltaPercent(p.prevCPU, total)
			if len(cores) > 0 {
				h.CpuCorePercents = make([]float64, len(cores))
				for i, c := range cores {
					if i < len(p.prevCores) {
						h.CpuCorePercents[i] = cpuDeltaPercent(p.prevCores[i], c)
					}
				}
			}
			p.prevCPU = total
			p.prevCores = cores
		}
	}

	// Memory and swap from /proc/meminfo.
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		m := parseLinuxMeminfo(string(data))
		h.MemTotalBytes = m.total
		h.MemUsedBytes = m.used
		h.MemAvailableBytes = m.available
		h.MemBuffersBytes = m.buffers
		h.MemCachedBytes = m.cached
		h.SwapTotalBytes = m.swapTotal
		h.SwapUsedBytes = m.swapUsed
	}

	// Load averages from /proc/loadavg.
	if data, err := os.ReadFile("/proc/loadavg"); err == nil {
		h.Load_1M, h.Load_5M, h.Load_15M = parseLinuxLoadavg(string(data))
	}

	// Uptime from /proc/uptime.
	if data, err := os.ReadFile("/proc/uptime"); err == nil {
		if fields := strings.Fields(string(data)); len(fields) >= 1 {
			if secs, err := strconv.ParseFloat(fields[0], 64); err == nil && secs > 0 {
				h.UptimeSeconds = uint64(secs)
			}
		}
	}

	// Primary disk usage (homeDir or /) for summary metrics.
	target := p.homeDir
	if target == "" {
		target = "/"
	}
	if total, used, _, ok := statfsUsage(target); ok {
		h.DiskTotalBytes = total
		h.DiskUsedBytes = used
	}

	// Network throughput from /proc/net/dev.
	var netIfaces []*nodev1.NetInterface
	if data, err := os.ReadFile("/proc/net/dev"); err == nil {
		curNet := parseLinuxNetDev(string(data))
		var dt float64
		if !p.prevNetAt.IsZero() {
			dt = now.Sub(p.prevNetAt).Seconds()
		}
		h.NetRxBytesPerSec, h.NetTxBytesPerSec, netIfaces = netDeltaRates(p.prevNet, curNet, dt)
		p.prevNet = curNet
		p.prevNetAt = now
	}

	// Process count (and detailed top CPU / memory when requested).
	if wantDetail {
		procCount, topCPU, topMem := p.sampleProcesses(dTotalCPU)
		h.ProcessCount = procCount
		detail := &nodev1.NodeHealthDetail{
			NetInterfaces: netIfaces,
			Disks:         sampleLinuxDisks(),
			TopCpu:        topCPU,
			TopMem:        topMem,
		}
		return h, detail
	}
	h.ProcessCount = countLinuxProcesses()
	return h, nil
}

func statfsUsage(path string) (total, used, avail uint64, ok bool) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return 0, 0, 0, false
	}
	bsize := uint64(fs.Bsize)
	total = fs.Blocks * bsize
	avail = fs.Bavail * bsize
	free := fs.Bfree * bsize
	if total >= free {
		used = total - free
	}
	return total, used, avail, total > 0
}

func sampleLinuxDisks() []*nodev1.DiskUsage {
	data, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return nil
	}
	mounts := parseLinuxMounts(string(data))
	out := make([]*nodev1.DiskUsage, 0, len(mounts))
	for _, m := range mounts {
		total, used, avail, ok := statfsUsage(m.mount)
		if !ok {
			continue
		}
		out = append(out, &nodev1.DiskUsage{
			Mount:      m.mount,
			UsedBytes:  used,
			AvailBytes: avail,
			TotalBytes: total,
		})
	}
	return out
}

func countLinuxProcesses() uint32 {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	var count uint32
	for _, e := range entries {
		name := e.Name()
		if len(name) > 0 && name[0] >= '0' && name[0] <= '9' {
			count++
		}
	}
	return count
}

func (p *platformHealth) sampleProcesses(dTotalCPU uint64) (uint32, []*nodev1.ProcessUsage, []*nodev1.ProcessUsage) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, nil, nil
	}
	// Use delta since the previous process snapshot rather than the last light tick,
	// so CPU% stays accurate when detail sampling starts after light ticks.
	procTotal := p.prevCPU.total
	var dSys uint64
	if p.prevProcTotal > 0 && procTotal > p.prevProcTotal {
		dSys = procTotal - p.prevProcTotal
	} else {
		dSys = dTotalCPU
	}
	nextTicks := make(map[int]uint64, len(entries))
	procs := make([]rawProc, 0, len(entries))
	var count uint32
	for _, e := range entries {
		name := e.Name()
		if len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		count++
		data, err := os.ReadFile(filepath.Join("/proc", name, "stat"))
		if err != nil {
			continue
		}
		comm, ticks, rssPages, ok := parseLinuxProcPIDStat(string(data))
		if !ok {
			continue
		}
		nextTicks[pid] = ticks
		var cpuPct float64
		if dSys > 0 && p.prevProcTicks != nil {
			if prev, exists := p.prevProcTicks[pid]; exists && ticks > prev {
				cpuPct = float64(ticks-prev) * 100 / float64(dSys)
			}
		}
		procs = append(procs, rawProc{
			name:       comm,
			cpuPercent: cpuPct,
			rssBytes:   uint64(rssPages) * p.pageSize,
		})
	}
	p.prevProcTicks = nextTicks
	p.prevProcTotal = procTotal
	topCPU, topMem := aggregateTopProcesses(procs, topProcessLimit)
	return count, topCPU, topMem
}
