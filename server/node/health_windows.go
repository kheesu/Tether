//go:build windows

package node

import (
	"cmp"
	"context"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
)

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")

	ntdll                 = windows.NewLazySystemDLL("ntdll.dll")
	procNtQuerySystemInfo = ntdll.NewProc("NtQuerySystemInformation")

	psapi                    = windows.NewLazySystemDLL("psapi.dll")
	procGetProcessMemoryInfo = psapi.NewProc("GetProcessMemoryInfo")
)

const (
	systemProcessorPerformanceInfoClass = 8
	mibIfTableNormal                    = 0
	ifOperStatusUp                      = 1
	ifTypeSoftwareLoopback              = 24
	ifTypeTunnel                        = 131
)

// memoryStatusEx is MEMORYSTATUSEX.
type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

// systemProcessorPerformanceInfo is SYSTEM_PROCESSOR_PERFORMANCE_INFORMATION (48 bytes).
type systemProcessorPerformanceInfo struct {
	IdleTime       int64
	KernelTime     int64
	UserTime       int64
	DpcTime        int64
	InterruptTime  int64
	InterruptCount uint32
	_              uint32
}

// processMemoryCounters is PROCESS_MEMORY_COUNTERS.
type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

func readStaticInfo() hostStaticInfo {
	info := hostStaticInfo{CPUCores: uint32(runtime.NumCPU())}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE); err == nil {
		product, _, _ := k.GetStringValue("ProductName")
		displayVer, _, _ := k.GetStringValue("DisplayVersion")
		buildStr, _, _ := k.GetStringValue("CurrentBuildNumber")
		k.Close()
		if buildNum, err := strconv.Atoi(buildStr); err == nil && buildNum >= 22000 {
			product = strings.Replace(product, "Windows 10", "Windows 11", 1)
		}
		info.OSName = strings.TrimSpace(product)
		switch {
		case displayVer != "" && buildStr != "":
			info.Kernel = fmt.Sprintf("Windows %s (%s)", displayVer, buildStr)
		case buildStr != "":
			info.Kernel = "Windows " + buildStr
		default:
			info.Kernel = info.OSName
		}
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE); err == nil {
		model, _, _ := k.GetStringValue("ProcessorNameString")
		k.Close()
		info.CPUModel = strings.TrimSpace(model)
	}
	return info
}

type platformHealth struct {
	homeDir       string
	prevCPU       cpuTimes
	prevCores     []cpuTimes
	prevNet       map[string]netCounters
	prevNetAt     time.Time
	prevProcTicks map[uint32]uint64
	prevProcTotal uint64
}

func newPlatformHealth(homeDir string) *platformHealth {
	return &platformHealth{homeDir: homeDir}
}

func (p *platformHealth) sample(_ context.Context, wantDetail bool) (*nodev1.NodeHealth, *nodev1.NodeHealthDetail) {
	now := time.Now()
	h := &nodev1.NodeHealth{
		SampleTime:    timestamppb.New(now),
		UptimeSeconds: uint64(windows.DurationSinceBoot().Seconds()),
	}

	// Aggregate CPU via GetSystemTimes (kernel includes idle).
	var idle, kernel, user windows.Filetime
	var dSysTotal uint64
	if r, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	); r != 0 {
		cur := cpuTimes{total: filetime(kernel) + filetime(user), idle: filetime(idle)}
		if p.prevCPU.total > 0 && cur.total > p.prevCPU.total {
			dSysTotal = cur.total - p.prevCPU.total
		}
		h.CpuPercent = cpuDeltaPercent(p.prevCPU, cur)
		p.prevCPU = cur
	}

	// Per-core CPU via NtQuerySystemInformation.
	if cores := readWindowsPerCoreCPU(); len(cores) > 0 {
		h.CpuCorePercents = make([]float64, len(cores))
		for i, c := range cores {
			if i < len(p.prevCores) {
				h.CpuCorePercents[i] = cpuDeltaPercent(p.prevCores[i], c)
			}
		}
		p.prevCores = cores
	}

	// Memory and pagefile (swap) via GlobalMemoryStatusEx.
	mem := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&mem))); r != 0 {
		h.MemTotalBytes = mem.TotalPhys
		h.MemAvailableBytes = mem.AvailPhys
		if mem.TotalPhys >= mem.AvailPhys {
			h.MemUsedBytes = mem.TotalPhys - mem.AvailPhys
		}
		// TotalPageFile is the system commit limit (RAM + pagefile).
		if mem.TotalPageFile > mem.TotalPhys {
			swapTotal := mem.TotalPageFile - mem.TotalPhys
			h.SwapTotalBytes = swapTotal
			var committed uint64
			if mem.TotalPageFile >= mem.AvailPageFile {
				committed = mem.TotalPageFile - mem.AvailPageFile
			}
			if committed > h.MemUsedBytes {
				swapUsed := committed - h.MemUsedBytes
				if swapUsed > swapTotal {
					swapUsed = swapTotal
				}
				h.SwapUsedBytes = swapUsed
			}
		}
	}

	// Primary disk usage (homeDir).
	if dir, err := windows.UTF16PtrFromString(p.homeDir); err == nil {
		var avail, total, free uint64
		if windows.GetDiskFreeSpaceEx(dir, &avail, &total, &free) == nil {
			h.DiskTotalBytes = total
			if total >= free {
				h.DiskUsedBytes = total - free
			}
		}
	}

	// Network throughput via GetIfTable2Ex.
	var netIfaces []*nodev1.NetInterface
	if curNet := readWindowsNetCounters(); len(curNet) > 0 {
		var dt float64
		if !p.prevNetAt.IsZero() {
			dt = now.Sub(p.prevNetAt).Seconds()
		}
		h.NetRxBytesPerSec, h.NetTxBytesPerSec, netIfaces = netDeltaRates(p.prevNet, curNet, dt)
		p.prevNet = curNet
		p.prevNetAt = now
	}

	// Process count and top processes.
	procCount, topCPU, topMem := p.sampleProcesses(wantDetail, dSysTotal)
	h.ProcessCount = procCount

	if !wantDetail {
		return h, nil
	}
	return h, &nodev1.NodeHealthDetail{
		NetInterfaces: netIfaces,
		Disks:         sampleWindowsDisks(),
		TopCpu:        topCPU,
		TopMem:        topMem,
	}
}

func filetime(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

func readWindowsPerCoreCPU() []cpuTimes {
	n := runtime.NumCPU()
	if n <= 0 {
		return nil
	}
	buf := make([]systemProcessorPerformanceInfo, n)
	var retLen uint32
	r, _, _ := procNtQuerySystemInfo.Call(
		uintptr(systemProcessorPerformanceInfoClass),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf))*unsafe.Sizeof(buf[0]),
		uintptr(unsafe.Pointer(&retLen)),
	)
	if r != 0 {
		return nil
	}
	count := int(uintptr(retLen) / unsafe.Sizeof(buf[0]))
	if count > len(buf) {
		count = len(buf)
	}
	out := make([]cpuTimes, count)
	for i := 0; i < count; i++ {
		idle := uint64(max(0, buf[i].IdleTime))
		total := uint64(max(0, buf[i].KernelTime)) + uint64(max(0, buf[i].UserTime))
		out[i] = cpuTimes{total: total, idle: idle}
	}
	return out
}

func readWindowsNetCounters() map[string]netCounters {
	var table *windows.MibIfTable2
	if err := windows.GetIfTable2Ex(mibIfTableNormal, &table); err != nil || table == nil {
		return nil
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))

	rows := unsafe.Slice(&table.Table[0], table.NumEntries)
	out := make(map[string]netCounters)
	for i := range rows {
		row := &rows[i]
		if row.OperStatus != ifOperStatusUp {
			continue
		}
		if row.Type == ifTypeSoftwareLoopback || row.Type == ifTypeTunnel || row.TunnelType != 0 {
			continue
		}
		if row.InOctets == 0 && row.OutOctets == 0 {
			continue
		}
		name := strings.TrimSpace(windows.UTF16ToString(row.Alias[:]))
		if name == "" {
			name = strings.TrimSpace(windows.UTF16ToString(row.Description[:]))
		}
		if name == "" {
			continue
		}
		out[name] = netCounters{rxBytes: row.InOctets, txBytes: row.OutOctets}
	}
	return out
}

func sampleWindowsDisks() []*nodev1.DiskUsage {
	buf := make([]uint16, 256)
	n, err := windows.GetLogicalDriveStrings(uint32(len(buf)), &buf[0])
	if err != nil || n == 0 {
		return nil
	}
	if int(n) > len(buf) {
		buf = make([]uint16, n)
		n, err = windows.GetLogicalDriveStrings(uint32(len(buf)), &buf[0])
		if err != nil || n == 0 {
			return nil
		}
	}
	var out []*nodev1.DiskUsage
	for start := 0; start < int(n); {
		end := start
		for end < int(n) && buf[end] != 0 {
			end++
		}
		if end == start {
			break
		}
		drivePtr := &buf[start]
		if windows.GetDriveType(drivePtr) == windows.DRIVE_FIXED {
			var avail, total, free uint64
			if windows.GetDiskFreeSpaceEx(drivePtr, &avail, &total, &free) == nil && total > 0 {
				var used uint64
				if total >= free {
					used = total - free
				}
				mount := strings.TrimRight(windows.UTF16ToString(buf[start:end]), `\`)
				out = append(out, &nodev1.DiskUsage{
					Mount:      mount,
					UsedBytes:  used,
					AvailBytes: avail,
					TotalBytes: total,
				})
			}
		}
		start = end + 1
	}
	slices.SortFunc(out, func(a, b *nodev1.DiskUsage) int {
		return cmp.Compare(a.Mount, b.Mount)
	})
	return out
}

func (p *platformHealth) sampleProcesses(wantDetail bool, dSysFallback uint64) (uint32, []*nodev1.ProcessUsage, []*nodev1.ProcessUsage) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, nil, nil
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return 0, nil, nil
	}

	var count uint32
	if !wantDetail {
		for {
			count++
			if err := windows.Process32Next(snap, &pe); err != nil {
				break
			}
		}
		return count, nil, nil
	}

	procTotal := p.prevCPU.total
	var dSys uint64
	if p.prevProcTotal > 0 && procTotal > p.prevProcTotal {
		dSys = procTotal - p.prevProcTotal
	} else {
		dSys = dSysFallback
	}
	nextTicks := make(map[uint32]uint64)
	var procs []rawProc
	for {
		count++
		pid := pe.ProcessID
		name := windows.UTF16ToString(pe.ExeFile[:])
		if pid != 0 && name != "" {
			if hProc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid); err == nil {
				var rss uint64
				var pmc processMemoryCounters
				pmc.CB = uint32(unsafe.Sizeof(pmc))
				if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(hProc), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.CB)); r != 0 {
					rss = uint64(pmc.WorkingSetSize)
				}
				var cpuPct float64
				var creation, exit, kernel, user windows.Filetime
				if windows.GetProcessTimes(hProc, &creation, &exit, &kernel, &user) == nil {
					ticks := filetime(kernel) + filetime(user)
					nextTicks[pid] = ticks
					if dSys > 0 && p.prevProcTicks != nil {
						if prev, ok := p.prevProcTicks[pid]; ok && ticks > prev {
							cpuPct = float64(ticks-prev) * 100 / float64(dSys)
						}
					}
				}
				windows.CloseHandle(hProc)
				procs = append(procs, rawProc{
					name:       name,
					cpuPercent: cpuPct,
					rssBytes:   rss,
				})
			}
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	p.prevProcTicks = nextTicks
	p.prevProcTotal = procTotal
	topCPU, topMem := aggregateTopProcesses(procs, topProcessLimit)
	return count, topCPU, topMem
}
