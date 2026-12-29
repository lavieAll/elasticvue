package oscollect

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type processRaw struct {
	info  ProcessInfo
	ticks int64
}

func (c *Collector) collectProcesses(snapshot *Snapshot, limit int) {
	entries, err := os.ReadDir(c.ProcRoot)
	if err != nil {
		snapshot.Partial = true
		snapshot.Errors = append(snapshot.Errors, "cannot list /proc")
		return
	}
	hz := 100.0
	uptime := float64(snapshot.Host.UptimeSec)
	if uptime <= 0 {
		uptime = 1
	}
	processes := []ProcessInfo{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, convErr := strconv.Atoi(entry.Name())
		if convErr != nil {
			continue
		}
		info, raw, ok := c.readProcess(pid)
		if !ok {
			continue
		}
		if raw.ticks > 0 {
			percent := float64(raw.ticks) / (uptime * hz) * 100
			info.CPUPercent = &percent
		}
		info.Elasticsearch = isElasticsearchProcess(info.Command)
		processes = append(processes, info)
	}
	sort.Slice(processes, func(a, b int) bool {
		left, right := 0.0, 0.0
		if processes[a].CPUPercent != nil {
			left = *processes[a].CPUPercent
		}
		if processes[b].CPUPercent != nil {
			right = *processes[b].CPUPercent
		}
		if left != right {
			return left > right
		}
		return processes[a].PID < processes[b].PID
	})
	if limit > 0 && len(processes) > limit {
		processes = processes[:limit]
	}
	snapshot.Processes = processes
}

func (c *Collector) readProcess(pid int) (ProcessInfo, processRaw, bool) {
	base := filepath.Join(c.ProcRoot, strconv.Itoa(pid))
	statData, err := os.ReadFile(filepath.Join(base, "stat"))
	if err != nil {
		return ProcessInfo{}, processRaw{}, false
	}
	info := ProcessInfo{PID: pid}
	raw := processRaw{}
	stat := string(statData)
	open := strings.Index(stat, "(")
	close := strings.LastIndex(stat, ")")
	if open < 0 || close < 0 || close <= open {
		return ProcessInfo{}, processRaw{}, false
	}
	info.Name = stat[open+1 : close]
	fields := strings.Fields(stat[close+1:])
	if len(fields) > 1 {
		info.State = fields[0]
		utime, _ := strconv.ParseInt(fields[11], 10, 64)
		stime, _ := strconv.ParseInt(fields[12], 10, 64)
		raw.ticks = utime + stime
		rssPages, _ := strconv.ParseInt(fields[21], 10, 64)
		rss := rssPages * int64(os.Getpagesize())
		info.RSSBytes = &rss
	}
	if data, err := os.ReadFile(filepath.Join(base, "cmdline")); err == nil {
		command := strings.TrimSpace(strings.ReplaceAll(string(data), "\x00", " "))
		info.Command = command
	}
	if info.Name == "" && info.Command != "" {
		info.Name = strings.Fields(info.Command)[0]
	}
	if fds, err := os.ReadDir(filepath.Join(base, "fd")); err == nil {
		count := len(fds)
		info.FDs = &count
	} else if os.IsPermission(err) {
		info.FDs = nil
	}
	if data, err := os.ReadFile(filepath.Join(base, "status")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "Uid:") {
				fields := strings.Fields(line)
				if len(fields) > 1 {
					info.User = fields[1]
				}
			}
		}
	}
	return info, raw, true
}

func isElasticsearchProcess(command string) bool {
	lower := strings.ToLower(command)
	if strings.Contains(lower, "org.elasticsearch.bootstrap.elasticsearch") {
		return true
	}
	if strings.Contains(lower, "opensearch") && strings.Contains(lower, "java") {
		return true
	}
	return strings.Contains(lower, "java") && strings.Contains(lower, "elasticsearch")
}

func (c *Collector) collectCgroup(snapshot *Snapshot) {
	path := ""
	version := ""
	if data, err := c.readProc("self/cgroup"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			parts := strings.SplitN(line, ":", 3)
			if len(parts) != 3 {
				continue
			}
			if parts[0] == "0" && parts[1] == "" {
				version = "v2"
				path = parts[2]
				break
			}
			if strings.Contains(parts[1], "cpu") {
				version = "v1"
				path = parts[2]
			}
		}
	}
	if version == "" {
		return
	}
	stats := &CgroupStats{Version: version, Path: path}
	if version == "v2" {
		base := "/sys/fs/cgroup"
		if data, err := os.ReadFile(filepath.Join(base, "cpu.max")); err == nil {
			fields := strings.Fields(string(data))
			if len(fields) == 2 && fields[0] != "max" {
				quota, _ := strconv.ParseFloat(fields[0], 64)
				period, _ := strconv.ParseFloat(fields[1], 64)
				if period > 0 {
					cores := quota / period
					stats.CPUQuotaCores = &cores
				}
			}
		}
		if data, err := os.ReadFile(filepath.Join(base, "cpu.stat")); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				fields := strings.Fields(line)
				if len(fields) == 2 && fields[0] == "usage_usec" {
					value, _ := strconv.ParseFloat(fields[1], 64)
					seconds := value / 1e6
					stats.CPUUsageSeconds = &seconds
				}
			}
		}
		if data, err := os.ReadFile(filepath.Join(base, "memory.max")); err == nil {
			value := strings.TrimSpace(string(data))
			if value != "max" {
				if limit, convErr := strconv.ParseInt(value, 10, 64); convErr == nil {
					stats.MemoryLimitBytes = &limit
				}
			}
		}
		if data, err := os.ReadFile(filepath.Join(base, "memory.current")); err == nil {
			if current, convErr := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); convErr == nil {
				stats.MemoryUsageBytes = &current
			}
		}
	} else {
		base := filepath.Join("/sys/fs/cgroup", "cpu", strings.TrimPrefix(path, "/"))
		if data, err := os.ReadFile(filepath.Join(base, "cpu.cfs_quota_us")); err == nil {
			quota, _ := strconv.ParseFloat(strings.TrimSpace(string(data)), 64)
			period := 100000.0
			if periodData, err := os.ReadFile(filepath.Join(base, "cpu.cfs_period_us")); err == nil {
				period, _ = strconv.ParseFloat(strings.TrimSpace(string(periodData)), 64)
			}
			if quota > 0 && period > 0 {
				cores := quota / period
				stats.CPUQuotaCores = &cores
			}
		}
		memBase := filepath.Join("/sys/fs/cgroup", "memory", strings.TrimPrefix(path, "/"))
		if data, err := os.ReadFile(filepath.Join(memBase, "memory.limit_in_bytes")); err == nil {
			if limit, convErr := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); convErr == nil {
				stats.MemoryLimitBytes = &limit
			}
		}
		if data, err := os.ReadFile(filepath.Join(memBase, "memory.usage_in_bytes")); err == nil {
			if current, convErr := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); convErr == nil {
				stats.MemoryUsageBytes = &current
			}
		}
	}
	if stats.CPUQuotaCores != nil || stats.MemoryLimitBytes != nil {
		snapshot.Cgroup = stats
	}
}
