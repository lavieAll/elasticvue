package oscollect

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type HostInfo struct {
	Hostname       string `json:"hostname"`
	Kernel         string `json:"kernel"`
	OS             string `json:"os"`
	OSVersion      string `json:"osVersion"`
	Architecture   string `json:"architecture"`
	UptimeSec      int64  `json:"uptimeSeconds"`
	BootTime       string `json:"bootTime,omitempty"`
	Virtualization string `json:"virtualization,omitempty"`
}

type CoreStats struct {
	CPU           int     `json:"cpu"`
	UsagePercent  float64 `json:"usagePercent"`
	UserPercent   float64 `json:"userPercent"`
	SystemPercent float64 `json:"systemPercent"`
	IOWaitPercent float64 `json:"iowaitPercent"`
	StealPercent  float64 `json:"stealPercent"`
	rawTimes      cpuTimes
}

type CPUStats struct {
	Cores         int         `json:"cores"`
	Model         string      `json:"model"`
	MHz           float64     `json:"mhz"`
	UsagePercent  float64     `json:"usagePercent"`
	UserPercent   float64     `json:"userPercent"`
	SystemPercent float64     `json:"systemPercent"`
	IOWaitPercent float64     `json:"iowaitPercent"`
	StealPercent  float64     `json:"stealPercent"`
	IdlePercent   float64     `json:"idlePercent"`
	PerCore       []CoreStats `json:"perCore"`
}

type MemoryStats struct {
	TotalBytes      int64    `json:"totalBytes"`
	AvailableBytes  int64    `json:"availableBytes"`
	FreeBytes       int64    `json:"freeBytes"`
	BuffersBytes    int64    `json:"buffersBytes"`
	CachedBytes     int64    `json:"cachedBytes"`
	UsedBytes       int64    `json:"usedBytes"`
	UsedPercent     float64  `json:"usedPercent"`
	SwapTotalBytes  int64    `json:"swapTotalBytes"`
	SwapFreeBytes   int64    `json:"swapFreeBytes"`
	SwapUsedPercent float64  `json:"swapUsedPercent"`
	DirtyBytes      int64    `json:"dirtyBytes"`
	WritebackBytes  int64    `json:"writebackBytes"`
	PageInPerSec    *float64 `json:"pageInPerSec,omitempty"`
	PageOutPerSec   *float64 `json:"pageOutPerSec,omitempty"`
}

type LoadStats struct {
	Load1        float64 `json:"load1"`
	Load5        float64 `json:"load5"`
	Load15       float64 `json:"load15"`
	RunningProcs int     `json:"runningProcesses"`
	TotalProcs   int     `json:"totalProcesses"`
	PerCoreLoad1 float64 `json:"perCoreLoad1"`
}

type PressureLine struct {
	Some10  float64 `json:"some10"`
	Some60  float64 `json:"some60"`
	Some300 float64 `json:"some300"`
	Full10  float64 `json:"full10"`
	Full60  float64 `json:"full60"`
	Full300 float64 `json:"full300"`
}

type PressureStats struct {
	Available bool         `json:"available"`
	CPU       PressureLine `json:"cpu"`
	Memory    PressureLine `json:"memory"`
	IO        PressureLine `json:"io"`
}

type DiskDevice struct {
	Name             string   `json:"name"`
	ReadsCompleted   int64    `json:"readsCompleted"`
	WritesCompleted  int64    `json:"writesCompleted"`
	ReadBytes        int64    `json:"readBytes"`
	WriteBytes       int64    `json:"writeBytes"`
	ReadOpsPerSec    *float64 `json:"readOpsPerSec,omitempty"`
	WriteOpsPerSec   *float64 `json:"writeOpsPerSec,omitempty"`
	ReadBytesPerSec  *float64 `json:"readBytesPerSec,omitempty"`
	WriteBytesPerSec *float64 `json:"writeBytesPerSec,omitempty"`
	IOWaitMs         int64    `json:"ioWaitMs"`
	IOTicks          int64    `json:"ioTicks"`
	IOUtilPercent    *float64 `json:"ioUtilPercent,omitempty"`
	AwaitMs          *float64 `json:"awaitMs,omitempty"`
	QueueDepth       *float64 `json:"queueDepth,omitempty"`
}

type Filesystem struct {
	Mount          string   `json:"mount"`
	Device         string   `json:"device"`
	Type           string   `json:"type"`
	TotalBytes     int64    `json:"totalBytes"`
	UsedBytes      int64    `json:"usedBytes"`
	AvailableBytes int64    `json:"availableBytes"`
	UsedPercent    *float64 `json:"usedPercent"`
	Inodes         int64    `json:"inodes"`
	InodesUsed     int64    `json:"inodesUsed"`
	InodesPercent  *float64 `json:"inodesPercent"`
	ReadOnly       bool     `json:"readOnly"`
}

type NetInterface struct {
	Name            string   `json:"name"`
	RxBytes         int64    `json:"rxBytes"`
	TxBytes         int64    `json:"txBytes"`
	RxPackets       int64    `json:"rxPackets"`
	TxPackets       int64    `json:"txPackets"`
	RxErrors        int64    `json:"rxErrors"`
	TxErrors        int64    `json:"txErrors"`
	RxDropped       int64    `json:"rxDropped"`
	TxDropped       int64    `json:"txDropped"`
	RxBytesPerSec   *float64 `json:"rxBytesPerSec,omitempty"`
	TxBytesPerSec   *float64 `json:"txBytesPerSec,omitempty"`
	RxPacketsPerSec *float64 `json:"rxPacketsPerSec,omitempty"`
	TxPacketsPerSec *float64 `json:"txPacketsPerSec,omitempty"`
}

type NetworkStats struct {
	Interfaces         []NetInterface `json:"interfaces"`
	TCPConnections     int64          `json:"tcpConnections"`
	TCPRetransSegs     int64          `json:"tcpRetransSegments"`
	TCPRetransPerSec   *float64       `json:"tcpRetransPerSec,omitempty"`
	TCPOutSegs         int64          `json:"tcpOutSegments"`
	UDPInDatagrams     int64          `json:"udpInDatagrams"`
	FileDescriptors    int64          `json:"fileDescriptors"`
	FileDescriptorsMax int64          `json:"fileDescriptorsMax"`
}

type ProcessInfo struct {
	PID           int      `json:"pid"`
	Name          string   `json:"name"`
	User          string   `json:"user,omitempty"`
	State         string   `json:"state"`
	CPUPercent    *float64 `json:"cpuPercent,omitempty"`
	RSSBytes      *int64   `json:"rssBytes,omitempty"`
	FDs           *int     `json:"fds,omitempty"`
	Command       string   `json:"command,omitempty"`
	Elasticsearch bool     `json:"elasticsearch,omitempty"`
}

type CgroupStats struct {
	Version          string   `json:"version"`
	Path             string   `json:"path"`
	CPUQuotaCores    *float64 `json:"cpuQuotaCores,omitempty"`
	CPUUsageSeconds  *float64 `json:"cpuUsageSeconds,omitempty"`
	MemoryLimitBytes *int64   `json:"memoryLimitBytes,omitempty"`
	MemoryUsageBytes *int64   `json:"memoryUsageBytes,omitempty"`
}

type Snapshot struct {
	Host        HostInfo      `json:"host"`
	Timestamp   time.Time     `json:"timestamp"`
	Warmup      bool          `json:"warmup"`
	Partial     bool          `json:"partial"`
	Errors      []string      `json:"errors,omitempty"`
	CPU         CPUStats      `json:"cpu"`
	Memory      MemoryStats   `json:"memory"`
	Load        LoadStats     `json:"load"`
	Pressure    PressureStats `json:"pressure"`
	Disks       []DiskDevice  `json:"disks"`
	Filesystems []Filesystem  `json:"filesystems"`
	Network     NetworkStats  `json:"network"`
	Processes   []ProcessInfo `json:"processes,omitempty"`
	Cgroup      *CgroupStats  `json:"cgroup,omitempty"`

	rawCPU     cpuTimes
	rawCores   []cpuTimes
	rawDisks   map[string]diskCounters
	rawNetwork map[string]netCounters
	rawVM      vmCounters
	rawTCP     tcpCounters
}

type Collector struct {
	Root     string
	ProcRoot string
	SysRoot  string
	EtcRoot  string
	Now      func() time.Time

	includeProcesses bool
	processLimit     int
	Files            map[string][]byte
}

func NewCollector(root string) *Collector {
	if root == "" {
		root = "/"
	}
	return &Collector{
		Root:             root,
		ProcRoot:         filepath.Join(root, "proc"),
		SysRoot:          filepath.Join(root, "sys"),
		EtcRoot:          filepath.Join(root, "etc"),
		Now:              time.Now,
		includeProcesses: true,
		processLimit:     10,
	}
}

func (c *Collector) readProc(name string) ([]byte, error) {
	if c.Files != nil {
		if data, ok := c.Files["proc/"+name]; ok {
			return data, nil
		}
		return nil, os.ErrNotExist
	}
	return os.ReadFile(filepath.Join(c.ProcRoot, name))
}

func (c *Collector) readSys(name string) ([]byte, error) {
	if c.Files != nil {
		if data, ok := c.Files["sys/"+name]; ok {
			return data, nil
		}
		return nil, os.ErrNotExist
	}
	return os.ReadFile(filepath.Join(c.SysRoot, name))
}

func (c *Collector) readEtc(name string) ([]byte, error) {
	if c.Files != nil {
		if data, ok := c.Files["etc/"+name]; ok {
			return data, nil
		}
		return nil, os.ErrNotExist
	}
	return os.ReadFile(filepath.Join(c.EtcRoot, name))
}

type cpuTimes struct {
	user, nice, system, idle, iowait, irq, softirq, steal float64
}

func (t cpuTimes) total() float64 {
	return t.user + t.nice + t.system + t.idle + t.iowait + t.irq + t.softirq + t.steal
}

func (t cpuTimes) idleAll() float64 {
	return t.idle + t.iowait
}

func parseCPUStatLine(fields []string) cpuTimes {
	values := make([]float64, 8)
	for index := 0; index < 8 && index+1 < len(fields); index++ {
		values[index], _ = strconv.ParseFloat(fields[index+1], 64)
	}
	return cpuTimes{
		user: values[0], nice: values[1], system: values[2], idle: values[3],
		iowait: values[4], irq: values[5], softirq: values[6], steal: values[7],
	}
}

func (c *Collector) readCPU(previous *Snapshot, snapshot *Snapshot) {
	data, err := c.readProc("stat")
	if err != nil {
		snapshot.Partial = true
		snapshot.Errors = append(snapshot.Errors, "cannot read /proc/stat")
		return
	}
	perCore := []CoreStats{}
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		name := fields[0]
		if name == "cpu" {
			current := parseCPUStatLine(fields)
			prior := cpuTimes{}
			if previous != nil {
				prior = previous.rawCPU
			}
			applyCPUPercent(&snapshot.CPU.UsagePercent, &snapshot.CPU.UserPercent, &snapshot.CPU.SystemPercent,
				&snapshot.CPU.IOWaitPercent, &snapshot.CPU.StealPercent, &snapshot.CPU.IdlePercent, current, prior)
			snapshot.rawCPU = current
			continue
		}
		if !strings.HasPrefix(name, "cpu") {
			continue
		}
		index, convErr := strconv.Atoi(strings.TrimPrefix(name, "cpu"))
		if convErr != nil {
			continue
		}
		current := parseCPUStatLine(fields)
		core := CoreStats{CPU: index}
		prior := current
		if previous != nil && index < len(previous.rawCores) {
			prior = previous.rawCores[index]
		}
		applyCorePercent(&core, current, prior)
		core.rawTimes = current
		perCore = append(perCore, core)
	}
	snapshot.rawCores = make([]cpuTimes, len(perCore))
	for index, core := range perCore {
		snapshot.rawCores[index] = core.rawTimes
	}
	snapshot.CPU.PerCore = perCore
	snapshot.CPU.Cores = len(perCore)
	if snapshot.CPU.Cores == 0 {
		snapshot.CPU.Cores = 1
	}
	snapshot.CPU.Model, snapshot.CPU.MHz = c.cpuInfo()
}

func applyCPUPercent(usage, user, system, iowait, steal, idle *float64, current, previous cpuTimes) {
	total := current.total() - previous.total()
	if total <= 0 {
		return
	}
	*usage = round2((total - (current.idleAll() - previous.idleAll())) / total * 100)
	*user = round2((current.user - previous.user) / total * 100)
	*system = round2((current.system - previous.system) / total * 100)
	*iowait = round2((current.iowait - previous.iowait) / total * 100)
	*steal = round2((current.steal - previous.steal) / total * 100)
	*idle = round2((current.idleAll() - previous.idleAll()) / total * 100)
}

func applyCorePercent(core *CoreStats, current, previous cpuTimes) {
	total := current.total() - previous.total()
	if total <= 0 {
		return
	}
	core.UsagePercent = round2((total - (current.idleAll() - previous.idleAll())) / total * 100)
	core.UserPercent = round2((current.user - previous.user) / total * 100)
	core.SystemPercent = round2((current.system - previous.system) / total * 100)
	core.IOWaitPercent = round2((current.iowait - previous.iowait) / total * 100)
	core.StealPercent = round2((current.steal - previous.steal) / total * 100)
}

func (c *Collector) cpuInfo() (string, float64) {
	data, err := c.readProc("cpuinfo")
	if err != nil {
		return "", 0
	}
	model := ""
	mhz := 0.0
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "model name") && model == "" {
			model = strings.TrimSpace(strings.TrimPrefix(line, "model name"))
			model = strings.TrimPrefix(model, ":")
			model = strings.TrimSpace(model)
		}
		if strings.HasPrefix(line, "cpu MHz") && mhz == 0 {
			value := strings.TrimSpace(strings.TrimPrefix(line, "cpu MHz"))
			value = strings.TrimSpace(strings.TrimPrefix(value, ":"))
			mhz, _ = strconv.ParseFloat(value, 64)
		}
	}
	return model, mhz
}

func round2(value float64) float64 {
	return float64(int(value*100+0.5)) / 100
}

func parseMeminfo(data []byte) map[string]int64 {
	values := map[string]int64{}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := scanner.Text()
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		fields := strings.Fields(parts[1])
		if len(fields) == 0 {
			continue
		}
		value, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			continue
		}
		if len(fields) > 1 && strings.EqualFold(fields[1], "kB") {
			value *= 1024
		}
		values[key] = value
	}
	return values
}
