package oscollect

import (
	"errors"
	"os"
	"strconv"
	"strings"
)

type diskCounters struct {
	reads         int64
	writes        int64
	readBytes     int64
	writeBytes    int64
	ioTicks       int64
	ioWaitMs      int64
	weightedMs    int64
	iosInProgress int64
}

func (c *Collector) collectPressure(snapshot *Snapshot) {
	pressure := PressureStats{}
	readLine := func(name string) (PressureLine, bool) {
		data, err := c.readProc("pressure/" + name)
		if err != nil {
			return PressureLine{}, false
		}
		return parsePressure(string(data)), true
	}
	cpuLine, cpuOK := readLine("cpu")
	memLine, memOK := readLine("memory")
	ioLine, ioOK := readLine("io")
	pressure.CPU = cpuLine
	pressure.Memory = memLine
	pressure.IO = ioLine
	pressure.Available = cpuOK || memOK || ioOK
	snapshot.Pressure = pressure
}

func parsePressure(data string) PressureLine {
	line := PressureLine{}
	for _, row := range strings.Split(data, "\n") {
		fields := strings.Fields(row)
		if len(fields) == 0 {
			continue
		}
		full := fields[0] == "full"
		for _, field := range fields[1:] {
			parts := strings.SplitN(field, "=", 2)
			if len(parts) != 2 {
				continue
			}
			value, err := strconv.ParseFloat(parts[1], 64)
			if err != nil {
				continue
			}
			switch parts[0] {
			case "avg10":
				if full {
					line.Full10 = value
				} else {
					line.Some10 = value
				}
			case "avg60":
				if full {
					line.Full60 = value
				} else {
					line.Some60 = value
				}
			case "avg300":
				if full {
					line.Full300 = value
				} else {
					line.Some300 = value
				}
			}
		}
	}
	return line
}

func (c *Collector) collectDisks(previous *Snapshot, snapshot *Snapshot) {
	data, err := c.readProc("diskstats")
	if err != nil {
		snapshot.Partial = true
		snapshot.Errors = append(snapshot.Errors, "cannot read /proc/diskstats")
		return
	}
	elapsed := 0.0
	if previous != nil {
		elapsed = snapshot.Timestamp.Sub(previous.Timestamp).Seconds()
	}
	devices := []DiskDevice{}
	counters := map[string]diskCounters{}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 14 {
			continue
		}
		name := fields[2]
		if skipDevice(name) {
			continue
		}
		readInt := func(index int) int64 {
			if index >= len(fields) {
				return 0
			}
			value, _ := strconv.ParseInt(fields[index], 10, 64)
			return value
		}
		current := diskCounters{
			reads:         readInt(3),
			readBytes:     readInt(5) * 512,
			writes:        readInt(7),
			writeBytes:    readInt(9) * 512,
			ioTicks:       readInt(12),
			ioWaitMs:      readInt(10) + readInt(11),
			weightedMs:    readInt(13),
			iosInProgress: readInt(11),
		}
		if current.reads == 0 && current.writes == 0 && current.readBytes == 0 && current.writeBytes == 0 {
			continue
		}
		device := DiskDevice{
			Name:            name,
			ReadsCompleted:  current.reads,
			WritesCompleted: current.writes,
			ReadBytes:       current.readBytes,
			WriteBytes:      current.writeBytes,
			IOTicks:         current.ioTicks,
			IOWaitMs:        current.ioWaitMs,
		}
		if previous != nil && elapsed > 0 {
			if prior, ok := previous.rawDisks[name]; ok {
				reads := float64(current.reads-prior.reads) / elapsed
				writes := float64(current.writes-prior.writes) / elapsed
				readBytes := float64(current.readBytes-prior.readBytes) / elapsed
				writeBytes := float64(current.writeBytes-prior.writeBytes) / elapsed
				ioUtil := float64(current.ioTicks-prior.ioTicks) / (elapsed * 1000) * 100
				ops := float64((current.reads - prior.reads) + (current.writes - prior.writes))
				await := 0.0
				if ops > 0 {
					await = float64((current.ioWaitMs - prior.ioWaitMs)) / ops
				}
				queue := float64(current.weightedMs-prior.weightedMs) / (elapsed * 1000)
				device.ReadOpsPerSec = &reads
				device.WriteOpsPerSec = &writes
				device.ReadBytesPerSec = &readBytes
				device.WriteBytesPerSec = &writeBytes
				device.IOUtilPercent = &ioUtil
				device.AwaitMs = &await
				device.QueueDepth = &queue
			}
		}
		devices = append(devices, device)
		counters[name] = current
	}
	snapshot.Disks = devices
	snapshot.rawDisks = counters
}

func skipDevice(name string) bool {
	for _, prefix := range []string{"loop", "ram", "fd", "sr", "zram"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func (c *Collector) collectFilesystems(snapshot *Snapshot) {
	data, err := c.readProc("mounts")
	if err != nil {
		snapshot.Partial = true
		snapshot.Errors = append(snapshot.Errors, "cannot read /proc/mounts")
		return
	}
	filesystems := []Filesystem{}
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		device := fields[0]
		mount := fields[1]
		fsType := fields[2]
		options := fields[3]
		if skipFilesystem(fsType) || seen[mount] {
			continue
		}
		if strings.Contains(device, "/dev/loop") {
			continue
		}
		seen[mount] = true
		stats, statErr := c.filesystemStats(mount)
		if statErr != nil {
			continue
		}
		entry := Filesystem{
			Mount:          mount,
			Device:         device,
			Type:           fsType,
			TotalBytes:     stats.total,
			UsedBytes:      stats.used,
			AvailableBytes: stats.available,
			Inodes:         stats.inodes,
			InodesUsed:     stats.inodesUsed,
			ReadOnly:       strings.Contains(options, "ro"),
		}
		if stats.total > 0 {
			percent := round2(float64(stats.used) / float64(stats.total) * 100)
			entry.UsedPercent = &percent
		}
		if stats.inodes > 0 {
			percent := round2(float64(stats.inodesUsed) / float64(stats.inodes) * 100)
			entry.InodesPercent = &percent
		}
		filesystems = append(filesystems, entry)
	}
	snapshot.Filesystems = filesystems
}

func (c *Collector) filesystemStats(mount string) (fsStats, error) {
	if c.Files != nil {
		data, ok := c.Files["statfs:"+mount]
		if !ok {
			return fsStats{}, os.ErrNotExist
		}
		fields := strings.Fields(string(data))
		if len(fields) < 5 {
			return fsStats{}, errors.New("invalid statfs output")
		}
		blockSize, _ := strconv.ParseInt(fields[0], 10, 64)
		blocks, _ := strconv.ParseInt(fields[1], 10, 64)
		availableBlocks, _ := strconv.ParseInt(fields[2], 10, 64)
		inodes, _ := strconv.ParseInt(fields[3], 10, 64)
		freeInodes, _ := strconv.ParseInt(fields[4], 10, 64)
		total := blocks * blockSize
		available := availableBlocks * blockSize
		used := total - available
		if used < 0 {
			used = 0
		}
		return fsStats{
			total:      total,
			used:       used,
			available:  available,
			inodes:     inodes,
			inodesUsed: inodes - freeInodes,
		}, nil
	}
	return statFS(c.Root, mount)
}

func skipFilesystem(fsType string) bool {
	switch fsType {
	case "proc", "sysfs", "devpts", "cgroup", "cgroup2", "pstore", "bpf", "tracefs", "debugfs",
		"securityfs", "devtmpfs", "autofs", "mqueue", "hugetlbfs", "configfs", "fusectl", "binfmt_misc",
		"rpc_pipefs", "nsfs", "squashfs", "nfsd":
		return true
	}
	return strings.HasPrefix(fsType, "fuse.gvfs")
}

func PrimaryFilesystems(snapshot *Snapshot) []Filesystem {
	primary := []Filesystem{}
	for _, filesystem := range snapshot.Filesystems {
		if filesystem.ReadOnly || filesystem.UsedPercent == nil {
			continue
		}
		switch filesystem.Type {
		case "tmpfs", "devtmpfs", "iso9660", "squashfs", "overlay":
			continue
		}
		primary = append(primary, filesystem)
	}
	if len(primary) == 0 {
		for _, filesystem := range snapshot.Filesystems {
			if filesystem.UsedPercent != nil {
				primary = append(primary, filesystem)
			}
		}
	}
	return primary
}

func (c *Collector) collectNetwork(previous *Snapshot, snapshot *Snapshot) {
	data, err := c.readProc("net/dev")
	if err != nil {
		snapshot.Partial = true
		snapshot.Errors = append(snapshot.Errors, "cannot read /proc/net/dev")
		return
	}
	elapsed := 0.0
	if previous != nil {
		elapsed = snapshot.Timestamp.Sub(previous.Timestamp).Seconds()
	}
	interfaces := []NetInterface{}
	counters := map[string]netCounters{}
	for _, line := range strings.Split(string(data), "\n") {
		index := strings.Index(line, ":")
		if index < 0 {
			continue
		}
		name := strings.TrimSpace(line[:index])
		if name == "" || name == "lo" {
			continue
		}
		fields := strings.Fields(line[index+1:])
		if len(fields) < 16 {
			continue
		}
		values := make([]int64, 16)
		for i := 0; i < 16; i++ {
			values[i], _ = strconv.ParseInt(fields[i], 10, 64)
		}
		current := netCounters{
			rxBytes: values[0], rxPackets: values[1], rxErrors: values[2], rxDropped: values[3],
			txBytes: values[8], txPackets: values[9], txErrors: values[10], txDropped: values[11],
		}
		entry := NetInterface{
			Name: name, RxBytes: current.rxBytes, TxBytes: current.txBytes,
			RxPackets: current.rxPackets, TxPackets: current.txPackets,
			RxErrors: current.rxErrors, TxErrors: current.txErrors,
			RxDropped: current.rxDropped, TxDropped: current.txDropped,
		}
		if previous != nil && elapsed > 0 {
			if prior, ok := previous.rawNetwork[name]; ok {
				rxBytes := float64(current.rxBytes-prior.rxBytes) / elapsed
				txBytes := float64(current.txBytes-prior.txBytes) / elapsed
				rxPackets := float64(current.rxPackets-prior.rxPackets) / elapsed
				txPackets := float64(current.txPackets-prior.txPackets) / elapsed
				entry.RxBytesPerSec = &rxBytes
				entry.TxBytesPerSec = &txBytes
				entry.RxPacketsPerSec = &rxPackets
				entry.TxPacketsPerSec = &txPackets
			}
		}
		interfaces = append(interfaces, entry)
		counters[name] = current
	}

	network := NetworkStats{Interfaces: interfaces}
	if data, err := c.readProc("net/snmp"); err == nil {
		current := parseSNMP(string(data))
		network.TCPRetransSegs = current.retrans
		network.TCPOutSegs = current.outSegs
		network.UDPInDatagrams = current.udpIn
		if previous != nil && elapsed > 0 {
			rate := float64(current.retrans-previous.rawTCP.retrans) / elapsed
			network.TCPRetransPerSec = &rate
		}
		snapshot.rawTCP = current
	}
	if data, err := c.readProc("net/sockstat"); err == nil {
		network.TCPConnections = parseSockstat(string(data))
	}
	if data, err := c.readProc("sys/fs/file-nr"); err == nil {
		fields := strings.Fields(string(data))
		if len(fields) >= 1 {
			network.FileDescriptors, _ = strconv.ParseInt(fields[0], 10, 64)
		}
		if len(fields) >= 3 {
			network.FileDescriptorsMax, _ = strconv.ParseInt(fields[2], 10, 64)
		}
	}
	snapshot.Network = network
	snapshot.rawNetwork = counters
}

type netCounters struct {
	rxBytes, rxPackets, rxErrors, rxDropped int64
	txBytes, txPackets, txErrors, txDropped int64
}

type tcpCounters struct {
	retrans int64
	outSegs int64
	udpIn   int64
}

func parseSNMP(data string) tcpCounters {
	counters := tcpCounters{}
	lines := strings.Split(data, "\n")
	for index := 0; index+1 < len(lines); index++ {
		header := strings.Fields(lines[index])
		values := strings.Fields(lines[index+1])
		if len(header) == 0 || len(values) < 2 || !strings.HasSuffix(header[0], ":") {
			continue
		}
		section := strings.TrimSuffix(header[0], ":")
		if section == "Tcp" {
			for i := 1; i < len(header) && i < len(values); i++ {
				value, _ := strconv.ParseInt(values[i], 10, 64)
				switch header[i] {
				case "OutSegs":
					counters.outSegs = value
				case "RetransSegs":
					counters.retrans = value
				}
			}
		}
		if section == "Udp" {
			for i := 1; i < len(header) && i < len(values); i++ {
				if header[i] == "InDatagrams" {
					counters.udpIn, _ = strconv.ParseInt(values[i], 10, 64)
				}
			}
		}
	}
	return counters
}

func parseSockstat(data string) int64 {
	for _, line := range strings.Split(data, "\n") {
		if !strings.HasPrefix(line, "TCP:") {
			continue
		}
		fields := strings.Fields(line)
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "inuse" {
				value, _ := strconv.ParseInt(fields[i+1], 10, 64)
				return value
			}
		}
	}
	return 0
}

func architecture() string {
	if value := os.Getenv("ESCTL_ARCH"); value != "" {
		return value
	}
	return runtimeArch()
}
