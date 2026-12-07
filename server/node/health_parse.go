package node

import (
	"cmp"
	"path"
	"slices"
	"strconv"
	"strings"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
)

type cpuTimes struct {
	total uint64
	idle  uint64
}

type netCounters struct {
	rxBytes uint64
	txBytes uint64
}

type rawProc struct {
	name       string
	cpuPercent float64
	rssBytes   uint64
}

type linuxMeminfo struct {
	total     uint64
	available uint64
	used      uint64
	buffers   uint64
	cached    uint64
	swapTotal uint64
	swapUsed  uint64
}

type linuxMount struct {
	device string
	mount  string
	fsType string
}

func cpuDeltaPercent(prev, cur cpuTimes) float64 {
	if prev.total == 0 || cur.total <= prev.total {
		return 0
	}
	dTotal := cur.total - prev.total
	var dIdle uint64
	if cur.idle > prev.idle {
		dIdle = cur.idle - prev.idle
	}
	if dIdle >= dTotal {
		return 0
	}
	pct := float64(dTotal-dIdle) * 100 / float64(dTotal)
	if pct > 100 {
		return 100
	}
	return pct
}

// netDeltaRates computes per-interface and aggregate rx/tx bytes/sec over dt seconds.
func netDeltaRates(prev, cur map[string]netCounters, dt float64) (totalRx, totalTx float64, ifaces []*nodev1.NetInterface) {
	if len(cur) == 0 {
		return 0, 0, nil
	}
	ifaces = make([]*nodev1.NetInterface, 0, len(cur))
	for name, c := range cur {
		var rxRate, txRate float64
		if dt > 0 && prev != nil {
			if p, ok := prev[name]; ok {
				if c.rxBytes >= p.rxBytes {
					rxRate = float64(c.rxBytes-p.rxBytes) / dt
				}
				if c.txBytes >= p.txBytes {
					txRate = float64(c.txBytes-p.txBytes) / dt
				}
			}
		}
		totalRx += rxRate
		totalTx += txRate
		ifaces = append(ifaces, &nodev1.NetInterface{
			Name:          name,
			RxBytesPerSec: rxRate,
			TxBytesPerSec: txRate,
		})
	}
	slices.SortFunc(ifaces, func(a, b *nodev1.NetInterface) int {
		aSum := a.RxBytesPerSec + a.TxBytesPerSec
		bSum := b.RxBytesPerSec + b.TxBytesPerSec
		if aSum != bSum {
			return cmp.Compare(bSum, aSum)
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return totalRx, totalTx, ifaces
}

// aggregateTopProcesses groups raw process samples by name and returns the top
// limit entries by CPU percent and by RSS bytes.
func aggregateTopProcesses(procs []rawProc, limit int) (topCPU, topMem []*nodev1.ProcessUsage) {
	if len(procs) == 0 || limit <= 0 {
		return nil, nil
	}
	byName := make(map[string]*nodev1.ProcessUsage, len(procs))
	for _, p := range procs {
		if p.name == "" {
			continue
		}
		agg, ok := byName[p.name]
		if !ok {
			agg = &nodev1.ProcessUsage{Name: p.name}
			byName[p.name] = agg
		}
		agg.Count++
		agg.CpuPercent += p.cpuPercent
		agg.RssBytes += p.rssBytes
	}
	all := make([]*nodev1.ProcessUsage, 0, len(byName))
	for _, agg := range byName {
		if agg.CpuPercent > 100 {
			agg.CpuPercent = 100
		}
		all = append(all, agg)
	}

	cpuSorted := make([]*nodev1.ProcessUsage, len(all))
	copy(cpuSorted, all)
	slices.SortFunc(cpuSorted, func(a, b *nodev1.ProcessUsage) int {
		if a.CpuPercent != b.CpuPercent {
			return cmp.Compare(b.CpuPercent, a.CpuPercent)
		}
		if a.RssBytes != b.RssBytes {
			return cmp.Compare(b.RssBytes, a.RssBytes)
		}
		return cmp.Compare(a.Name, b.Name)
	})
	for _, p := range cpuSorted {
		if len(topCPU) >= limit {
			break
		}
		if p.CpuPercent <= 0 {
			continue
		}
		topCPU = append(topCPU, &nodev1.ProcessUsage{
			Name:       p.Name,
			Count:      p.Count,
			CpuPercent: p.CpuPercent,
			RssBytes:   p.RssBytes,
		})
	}

	memSorted := make([]*nodev1.ProcessUsage, len(all))
	copy(memSorted, all)
	slices.SortFunc(memSorted, func(a, b *nodev1.ProcessUsage) int {
		if a.RssBytes != b.RssBytes {
			return cmp.Compare(b.RssBytes, a.RssBytes)
		}
		if a.CpuPercent != b.CpuPercent {
			return cmp.Compare(b.CpuPercent, a.CpuPercent)
		}
		return cmp.Compare(a.Name, b.Name)
	})
	for _, p := range memSorted {
		if len(topMem) >= limit {
			break
		}
		if p.RssBytes == 0 {
			continue
		}
		topMem = append(topMem, &nodev1.ProcessUsage{
			Name:       p.Name,
			Count:      p.Count,
			CpuPercent: p.CpuPercent,
			RssBytes:   p.RssBytes,
		})
	}
	return topCPU, topMem
}

// --- Linux /proc parsers ---

func parseLinuxProcStat(data string) (total cpuTimes, cores []cpuTimes, ok bool) {
	for line := range strings.SplitSeq(data, "\n") {
		if !strings.HasPrefix(line, "cpu") {
			if ok {
				break
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		var t cpuTimes
		for i := 1; i < len(fields); i++ {
			v, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil {
				continue
			}
			t.total += v
			if i == 4 || i == 5 { // idle + iowait
				t.idle += v
			}
		}
		if fields[0] == "cpu" {
			total = t
			ok = t.total > 0
		} else if len(fields[0]) > 3 && fields[0][3] >= '0' && fields[0][3] <= '9' {
			cores = append(cores, t)
		}
	}
	return total, cores, ok
}

func parseLinuxMeminfo(data string) linuxMeminfo {
	var m linuxMeminfo
	var memFree, cached, sReclaimable, swapFree uint64
	var hasAvail bool
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		bytes := val * 1024
		switch fields[0] {
		case "MemTotal:":
			m.total = bytes
		case "MemFree:":
			memFree = bytes
		case "MemAvailable:":
			m.available = bytes
			hasAvail = true
		case "Buffers:":
			m.buffers = bytes
		case "Cached:":
			cached = bytes
		case "SReclaimable:":
			sReclaimable = bytes
		case "SwapTotal:":
			m.swapTotal = bytes
		case "SwapFree:":
			swapFree = bytes
		}
	}
	m.cached = cached + sReclaimable
	if !hasAvail {
		m.available = memFree + m.buffers + m.cached
		if m.available > m.total {
			m.available = m.total
		}
	}
	if m.total >= m.available {
		m.used = m.total - m.available
	}
	if m.swapTotal >= swapFree {
		m.swapUsed = m.swapTotal - swapFree
	}
	return m
}

func parseLinuxLoadavg(data string) (l1, l5, l15 float64) {
	fields := strings.Fields(data)
	if len(fields) >= 1 {
		l1, _ = strconv.ParseFloat(fields[0], 64)
	}
	if len(fields) >= 2 {
		l5, _ = strconv.ParseFloat(fields[1], 64)
	}
	if len(fields) >= 3 {
		l15, _ = strconv.ParseFloat(fields[2], 64)
	}
	return l1, l5, l15
}

func parseLinuxNetDev(data string) map[string]netCounters {
	out := make(map[string]netCounters)
	for line := range strings.SplitSeq(data, "\n") {
		iface, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name := strings.TrimSpace(iface)
		if name == "" || name == "lo" || strings.HasPrefix(name, "veth") {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 10 {
			continue
		}
		rx, err1 := strconv.ParseUint(fields[0], 10, 64)
		tx, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		// Skip completely idle virtual interfaces that have never transferred data.
		if rx == 0 && tx == 0 {
			continue
		}
		out[name] = netCounters{rxBytes: rx, txBytes: tx}
	}
	return out
}

var linuxPseudoFS = map[string]bool{
	"autofs": true, "binfmt_misc": true, "bpf": true, "cgroup": true, "cgroup2": true,
	"configfs": true, "debugfs": true, "devpts": true, "devtmpfs": true, "efivarfs": true,
	"fuse.lxcfs": true, "fuse.portal": true, "fusectl": true, "hugetlbfs": true,
	"mqueue": true, "nsfs": true, "overlay": true, "proc": true, "pstore": true,
	"ramfs": true, "rpc_pipefs": true, "securityfs": true, "selinuxfs": true,
	"squashfs": true, "sysfs": true, "tmpfs": true, "tracefs": true,
}

func unescapeMountPath(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

func parseLinuxMounts(data string) []linuxMount {
	byDevice := make(map[string]linuxMount)
	var order []string
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		dev := fields[0]
		mnt := unescapeMountPath(fields[1])
		fsType := fields[2]
		if linuxPseudoFS[fsType] {
			continue
		}
		if strings.HasPrefix(mnt, "/proc") ||
			strings.HasPrefix(mnt, "/sys") ||
			strings.HasPrefix(mnt, "/dev") ||
			strings.HasPrefix(mnt, "/run") ||
			strings.HasPrefix(mnt, "/snap/") ||
			strings.HasPrefix(mnt, "/var/lib/docker/") ||
			strings.HasPrefix(mnt, "/var/lib/containerd/") {
			continue
		}
		// Keep shortest mount path per backing device so bind mounts do not duplicate disks.
		if existing, ok := byDevice[dev]; ok {
			if len(mnt) < len(existing.mount) {
				byDevice[dev] = linuxMount{device: dev, mount: mnt, fsType: fsType}
			}
			continue
		}
		byDevice[dev] = linuxMount{device: dev, mount: mnt, fsType: fsType}
		order = append(order, dev)
	}
	out := make([]linuxMount, 0, len(order))
	for _, dev := range order {
		out = append(out, byDevice[dev])
	}
	slices.SortFunc(out, func(a, b linuxMount) int {
		if a.mount == "/" {
			return -1
		}
		if b.mount == "/" {
			return 1
		}
		return cmp.Compare(a.mount, b.mount)
	})
	return out
}

// parseLinuxProcPIDStat parses a /proc/[pid]/stat line safely even when the
// process name inside parentheses contains spaces or nested parentheses.
func parseLinuxProcPIDStat(data string) (comm string, cpuTicks uint64, rssPages int64, ok bool) {
	openIdx := strings.IndexByte(data, '(')
	closeIdx := strings.LastIndexByte(data, ')')
	if openIdx < 0 || closeIdx <= openIdx+1 || closeIdx+2 >= len(data) {
		return "", 0, 0, false
	}
	comm = data[openIdx+1 : closeIdx]
	// Fields after ") " start at field 3 (state = index 0):
	// utime = field 14 (index 11), stime = field 15 (index 12), rss = field 24 (index 21).
	rest := strings.Fields(data[closeIdx+1:])
	if len(rest) <= 21 {
		return "", 0, 0, false
	}
	utime, err1 := strconv.ParseUint(rest[11], 10, 64)
	stime, err2 := strconv.ParseUint(rest[12], 10, 64)
	rss, err3 := strconv.ParseInt(rest[21], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return "", 0, 0, false
	}
	if rss < 0 {
		rss = 0
	}
	return comm, utime + stime, rss, true
}

func parseLinuxOSRelease(data string) string {
	var name, version string
	for line := range strings.SplitSeq(data, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "PRETTY_NAME":
			if v != "" {
				return v
			}
		case "NAME":
			name = v
		case "VERSION_ID":
			version = v
		}
	}
	return strings.TrimSpace(name + " " + version)
}

func parseLinuxCPUModel(data string) string {
	for line := range strings.SplitSeq(data, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if k == "model name" || k == "Model name" || k == "Hardware" || k == "Processor" {
			return v
		}
	}
	return ""
}

// --- Darwin text parsers (pure Go so fixtures run on Linux too) ---

func parseDarwinVMStat(data string, totalBytes uint64) (used, avail, cached uint64, ok bool) {
	pageSize := uint64(4096)
	var free, active, inactive, speculative, wired, purgeable, fileBacked, compressed uint64
	var seen bool
	for line := range strings.SplitSeq(data, "\n") {
		if strings.Contains(line, "page size of ") {
			_, after, has := strings.Cut(line, "page size of ")
			if has {
				if fields := strings.Fields(after); len(fields) > 0 {
					if ps, err := strconv.ParseUint(fields[0], 10, 64); err == nil && ps > 0 {
						pageSize = ps
					}
				}
			}
			continue
		}
		k, v, has := strings.Cut(line, ":")
		if !has {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimRight(strings.TrimSpace(v), "."), 10, 64)
		if err != nil {
			continue
		}
		seen = true
		switch strings.TrimSpace(k) {
		case "Pages free":
			free = n
		case "Pages active":
			active = n
		case "Pages inactive":
			inactive = n
		case "Pages speculative":
			speculative = n
		case "Pages wired down":
			wired = n
		case "Pages purgeable":
			purgeable = n
		case "File-backed pages":
			fileBacked = n
		case "Pages occupied by compressor":
			compressed = n
		}
	}
	if !seen {
		return 0, 0, 0, false
	}
	// macOS Activity Monitor "Memory Used" = App Memory + Wired + Compressed.
	// When File-backed pages is reported, active + inactive - fileBacked approximates anonymous app pages.
	if fileBacked > 0 {
		cached = (fileBacked + purgeable) * pageSize
		app := active + inactive
		if app >= fileBacked {
			app -= fileBacked
		} else {
			app = 0
		}
		used = (app + wired + compressed) * pageSize
	} else {
		cached = (inactive + purgeable) * pageSize
		used = (active + wired + compressed) * pageSize
	}
	if totalBytes > 0 && used > totalBytes {
		used = totalBytes
	}
	if totalBytes >= used {
		avail = totalBytes - used
	} else {
		avail = (free + inactive + speculative) * pageSize
	}
	return used, avail, cached, true
}

// parseDarwinNetstat parses `netstat -ibn` output and aggregates link-layer
// byte counters per active non-loopback interface.
func parseDarwinNetstat(data string) map[string]netCounters {
	out := make(map[string]netCounters)
	lines := strings.Split(data, "\n")
	if len(lines) < 2 {
		return out
	}
	header := strings.Fields(lines[0])
	iIdx, oIdx, netIdx := -1, -1, -1
	for i, col := range header {
		switch col {
		case "Network":
			netIdx = i
		case "Ibytes":
			iIdx = i
		case "Obytes":
			oIdx = i
		}
	}
	if iIdx < 0 || oIdx < 0 || netIdx < 0 {
		return out
	}
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name := strings.TrimSuffix(fields[0], "*")
		if name == "" || strings.HasPrefix(name, "lo") || strings.HasPrefix(name, "awdl") || strings.HasPrefix(name, "llw") {
			continue
		}
		if netIdx >= len(fields) || !strings.HasPrefix(fields[netIdx], "<Link#") {
			continue
		}
		// Some Link rows omit the Address column (shifting subsequent columns left by 1).
		shift := len(header) - len(fields)
		if shift < 0 || shift > 1 {
			continue
		}
		ii := iIdx - shift
		oi := oIdx - shift
		if ii < 0 || oi < 0 || ii >= len(fields) || oi >= len(fields) {
			continue
		}
		rx, err1 := strconv.ParseUint(fields[ii], 10, 64)
		tx, err2 := strconv.ParseUint(fields[oi], 10, 64)
		if err1 != nil || err2 != nil || (rx == 0 && tx == 0) {
			continue
		}
		// Deduplicate if multiple Link# lines appear for the same interface.
		if prev, exists := out[name]; !exists || rx+tx > prev.rxBytes+prev.txBytes {
			out[name] = netCounters{rxBytes: rx, txBytes: tx}
		}
	}
	return out
}

// parseDarwinPS parses `ps -A -o %cpu=,rss=,comm=` output, normalizing CPU% to
// 0-100 across numCPU logical cores. Putting comm= last preserves spaces in names.
func parseDarwinPS(data string, numCPU int) (totalCPUPct float64, procCount uint32, procs []rawProc) {
	if numCPU <= 0 {
		numCPU = 1
	}
	for line := range strings.SplitSeq(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Parse first two whitespace-delimited columns (%cpu, rss_kib), remainder is comm.
		cpuStr, rest, ok1 := splitFirstField(line)
		if !ok1 {
			continue
		}
		rssStr, commRaw, ok2 := splitFirstField(rest)
		if !ok2 {
			continue
		}
		cpuVal, err1 := strconv.ParseFloat(cpuStr, 64)
		rssKiB, err2 := strconv.ParseUint(rssStr, 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		procCount++
		normCPU := cpuVal / float64(numCPU)
		totalCPUPct += normCPU
		name := strings.TrimSpace(commRaw)
		if name != "" {
			name = path.Base(name)
		}
		procs = append(procs, rawProc{
			name:       name,
			cpuPercent: normCPU,
			rssBytes:   rssKiB * 1024,
		})
	}
	if totalCPUPct > 100 {
		totalCPUPct = 100
	}
	return totalCPUPct, procCount, procs
}

func splitFirstField(s string) (field, rest string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", false
	}
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, "", false
	}
	return s[:i], strings.TrimSpace(s[i+1:]), true
}

// filterDarwinMount filters macOS APFS system sub-volumes and pseudo mounts,
// mapping /System/Volumes/Data to "/" so macOS reports a single root volume.
func filterDarwinMount(mount, fsType string) (displayMount string, keep bool) {
	switch fsType {
	case "devfs", "autofs", "nullfs", "fdesc", "volfs", "mtmfs", "synthfs":
		return "", false
	}
	if mount == "/System/Volumes/Data" {
		return "/", true
	}
	if mount == "/" || strings.HasPrefix(mount, "/System/Volumes/") || strings.HasPrefix(mount, "/private/var/vm") {
		// On modern macOS, "/" is the read-only sealed system snapshot and
		// /System/Volumes/Data holds the actual writable data volume.
		return "", false
	}
	return mount, true
}
