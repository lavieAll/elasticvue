package oscollect

import (
	"strconv"
	"strings"
	"time"
)

type vmCounters struct {
	pswpin  int64
	pswpout int64
}

func (c *Collector) collectMemory(previous *Snapshot, snapshot *Snapshot) {
	data, err := c.readProc("meminfo")
	if err != nil {
		snapshot.Partial = true
		snapshot.Errors = append(snapshot.Errors, "cannot read /proc/meminfo")
		return
	}
	values := parseMeminfo(data)
	memory := MemoryStats{
		TotalBytes:     values["MemTotal"],
		FreeBytes:      values["MemFree"],
		BuffersBytes:   values["Buffers"],
		CachedBytes:    values["Cached"],
		SwapTotalBytes: values["SwapTotal"],
		SwapFreeBytes:  values["SwapFree"],
		DirtyBytes:     values["Dirty"],
		WritebackBytes: values["Writeback"],
	}
	if available, ok := values["MemAvailable"]; ok {
		memory.AvailableBytes = available
	} else {
		memory.AvailableBytes = memory.FreeBytes + memory.BuffersBytes + memory.CachedBytes
	}
	if memory.TotalBytes > 0 {
		memory.UsedBytes = memory.TotalBytes - memory.AvailableBytes
		if memory.UsedBytes < 0 {
			memory.UsedBytes = 0
		}
		memory.UsedPercent = round2(float64(memory.UsedBytes) / float64(memory.TotalBytes) * 100)
	}
	if memory.SwapTotalBytes > 0 {
		used := memory.SwapTotalBytes - memory.SwapFreeBytes
		if used < 0 {
			used = 0
		}
		memory.SwapUsedPercent = round2(float64(used) / float64(memory.SwapTotalBytes) * 100)
	}

	vmstat, vmErr := c.readProc("vmstat")
	if vmErr == nil {
		current := parseVMStat(vmstat)
		if previous != nil {
			elapsed := snapshot.Timestamp.Sub(previous.Timestamp).Seconds()
			if elapsed > 0 {
				pageIn := float64(current.pswpin-previous.rawVM.pswpin) / elapsed
				pageOut := float64(current.pswpout-previous.rawVM.pswpout) / elapsed
				memory.PageInPerSec = &pageIn
				memory.PageOutPerSec = &pageOut
			}
		}
		snapshot.rawVM = current
	}
	snapshot.Memory = memory
}

func parseVMStat(data []byte) vmCounters {
	counters := vmCounters{}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		value, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "pswpin":
			counters.pswpin = value
		case "pswpout":
			counters.pswpout = value
		}
	}
	return counters
}

func (c *Collector) collectLoad(snapshot *Snapshot) {
	data, err := c.readProc("loadavg")
	if err != nil {
		snapshot.Partial = true
		snapshot.Errors = append(snapshot.Errors, "cannot read /proc/loadavg")
		return
	}
	fields := strings.Fields(string(data))
	if len(fields) < 4 {
		return
	}
	load := LoadStats{}
	load.Load1, _ = strconv.ParseFloat(fields[0], 64)
	load.Load5, _ = strconv.ParseFloat(fields[1], 64)
	load.Load15, _ = strconv.ParseFloat(fields[2], 64)
	procs := strings.SplitN(fields[3], "/", 2)
	if len(procs) == 2 {
		load.RunningProcs, _ = strconv.Atoi(procs[0])
		load.TotalProcs, _ = strconv.Atoi(procs[1])
	}
	if snapshot.CPU.Cores > 0 {
		load.PerCoreLoad1 = round2(load.Load1 / float64(snapshot.CPU.Cores))
	}
	snapshot.Load = load
}

func (c *Collector) collectSystem(snapshot *Snapshot) {
	host := HostInfo{}
	if c.Files != nil {
		host.Hostname = strings.TrimSpace(string(c.Files["proc/sys/kernel/hostname"]))
	} else {
		host.Hostname, _ = hostname()
	}
	if data, err := c.readProc("version"); err == nil {
		host.Kernel = strings.TrimSpace(string(data))
	}
	if data, err := c.readEtc("os-release"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) != 2 {
				continue
			}
			key := strings.TrimSpace(parts[0])
			value := strings.Trim(strings.TrimSpace(parts[1]), `"`)
			switch key {
			case "PRETTY_NAME":
				host.OS = value
			case "VERSION_ID":
				host.OSVersion = value
			}
		}
	}
	host.Architecture = architecture()
	if data, err := c.readProc("uptime"); err == nil {
		fields := strings.Fields(string(data))
		if len(fields) > 0 {
			uptime, _ := strconv.ParseFloat(fields[0], 64)
			host.UptimeSec = int64(uptime)
			snapshot.Timestamp = c.Now()
			boot := snapshot.Timestamp.Add(-time.Duration(uptime * float64(time.Second)))
			host.BootTime = boot.Format("2006-01-02T15:04:05Z07:00")
		}
	}
	if data, err := c.readSys("devices/virtual/dmi/id/product_name"); err == nil {
		host.Virtualization = strings.TrimSpace(string(data))
	}
	snapshot.Host = host
}
