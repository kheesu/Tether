//go:build darwin

package node

import (
	"cmp"
	"context"
	"encoding/binary"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

const darwinCmdTimeout = 1500 * time.Millisecond

func readStaticInfo() hostStaticInfo {
	info := hostStaticInfo{CPUCores: uint32(runtime.NumCPU())}
	ostype, _ := unix.Sysctl("kern.ostype")
	osrel, _ := unix.Sysctl("kern.osrelease")
	info.Kernel = strings.TrimSpace(ostype + " " + osrel)
	if model, err := unix.Sysctl("machdep.cpu.brand_string"); err == nil {
		info.CPUModel = strings.TrimSpace(model)
	}
	ctx, cancel := context.WithTimeout(context.Background(), darwinCmdTimeout)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "sw_vers", "-productVersion").Output(); err == nil {
		if ver := strings.TrimSpace(string(out)); ver != "" {
			info.OSName = "macOS " + ver
		}
	}
	if info.OSName == "" {
		info.OSName = "macOS"
	}
	return info
}

type platformHealth struct {
	homeDir   string
	prevNet   map[string]netCounters
	prevNetAt time.Time
}

func newPlatformHealth(homeDir string) *platformHealth {
	return &platformHealth{homeDir: homeDir}
}

func (p *platformHealth) sample(ctx context.Context, wantDetail bool) (*nodev1.NodeHealth, *nodev1.NodeHealthDetail) {
	now := time.Now()
	h := &nodev1.NodeHealth{SampleTime: timestamppb.New(now)}

	// Total RAM via sysctl hw.memsize (zero exec).
	if total, err := unix.SysctlUint64("hw.memsize"); err == nil {
		h.MemTotalBytes = total
	}

	// Swap usage via sysctl vm.swapusage (struct xsw_usage: total, avail, used uint64 LE).
	if raw, err := unix.SysctlRaw("vm.swapusage"); err == nil && len(raw) >= 24 {
		h.SwapTotalBytes = binary.LittleEndian.Uint64(raw[0:8])
		h.SwapUsedBytes = binary.LittleEndian.Uint64(raw[16:24])
	}

	// Load average via sysctl vm.loadavg (struct loadavg: 3x uint32 + 4B pad + int64 fscale).
	if raw, err := unix.SysctlRaw("vm.loadavg"); err == nil && len(raw) >= 24 {
		scale := float64(binary.LittleEndian.Uint64(raw[16:24]))
		if scale > 0 {
			h.Load_1M = float64(binary.LittleEndian.Uint32(raw[0:4])) / scale
			h.Load_5M = float64(binary.LittleEndian.Uint32(raw[4:8])) / scale
			h.Load_15M = float64(binary.LittleEndian.Uint32(raw[8:12])) / scale
		}
	}

	// Uptime via sysctl kern.boottime (zero exec).
	if tv, err := unix.SysctlTimeval("kern.boottime"); err == nil && tv.Sec > 0 {
		if up := now.Unix() - tv.Sec; up > 0 {
			h.UptimeSeconds = uint64(up)
		}
	}

	// Used / available / cached RAM via vm_stat with bounded timeout.
	if out, ok := runDarwinCmd(ctx, "vm_stat"); ok {
		if used, avail, cached, parsed := parseDarwinVMStat(out, h.MemTotalBytes); parsed {
			h.MemUsedBytes = used
			h.MemAvailableBytes = avail
			h.MemCachedBytes = cached
		}
	}

	// Primary disk usage via statfs.
	target := p.homeDir
	if target == "" {
		target = "/"
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(target, &fs); err == nil {
		bsize := uint64(fs.Bsize)
		h.DiskTotalBytes = fs.Blocks * bsize
		free := fs.Bfree * bsize
		if h.DiskTotalBytes >= free {
			h.DiskUsedBytes = h.DiskTotalBytes - free
		}
	}

	// Network throughput via netstat -ibn.
	var netIfaces []*nodev1.NetInterface
	if out, ok := runDarwinCmd(ctx, "netstat", "-ibn"); ok {
		curNet := parseDarwinNetstat(out)
		var dt float64
		if !p.prevNetAt.IsZero() {
			dt = now.Sub(p.prevNetAt).Seconds()
		}
		h.NetRxBytesPerSec, h.NetTxBytesPerSec, netIfaces = netDeltaRates(p.prevNet, curNet, dt)
		p.prevNet = curNet
		p.prevNetAt = now
	}

	// CPU %, process count, and top processes in a single ps invocation.
	var topCPU, topMem []*nodev1.ProcessUsage
	if out, ok := runDarwinCmd(ctx, "ps", "-A", "-o", "%cpu=,rss=,comm="); ok {
		cpuPct, procCount, procs := parseDarwinPS(out, runtime.NumCPU())
		h.CpuPercent = cpuPct
		h.ProcessCount = procCount
		if wantDetail {
			topCPU, topMem = aggregateTopProcesses(procs, topProcessLimit)
		}
	} else if cpus := runtime.NumCPU(); cpus > 0 && h.Load_1M > 0 {
		pct := (h.Load_1M / float64(cpus)) * 100
		if pct > 100 {
			pct = 100
		}
		h.CpuPercent = pct
	}

	if !wantDetail {
		return h, nil
	}
	return h, &nodev1.NodeHealthDetail{
		NetInterfaces: netIfaces,
		Disks:         sampleDarwinDisks(),
		TopCpu:        topCPU,
		TopMem:        topMem,
	}
}

func runDarwinCmd(ctx context.Context, name string, args ...string) (string, bool) {
	cctx, cancel := context.WithTimeout(ctx, darwinCmdTimeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, name, args...).Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}

func sampleDarwinDisks() []*nodev1.DiskUsage {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil || n <= 0 {
		return nil
	}
	buf := make([]unix.Statfs_t, n)
	n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT)
	if err != nil || n <= 0 {
		return nil
	}
	seen := make(map[string]bool)
	out := make([]*nodev1.DiskUsage, 0, n)
	for _, st := range buf[:n] {
		mnt := unix.ByteSliceToString(st.Mntonname[:])
		fsType := unix.ByteSliceToString(st.Fstypename[:])
		display, keep := filterDarwinMount(mnt, fsType)
		if !keep || seen[display] {
			continue
		}
		bsize := uint64(st.Bsize)
		total := st.Blocks * bsize
		if total == 0 {
			continue
		}
		avail := st.Bavail * bsize
		free := st.Bfree * bsize
		var used uint64
		if total >= free {
			used = total - free
		}
		seen[display] = true
		out = append(out, &nodev1.DiskUsage{
			Mount:      display,
			UsedBytes:  used,
			AvailBytes: avail,
			TotalBytes: total,
		})
	}
	slices.SortFunc(out, func(a, b *nodev1.DiskUsage) int {
		if a.Mount == "/" {
			return -1
		}
		if b.Mount == "/" {
			return 1
		}
		return cmp.Compare(a.Mount, b.Mount)
	})
	return out
}
