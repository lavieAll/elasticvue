package oscollect

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadFixture(t *testing.T, name string) map[string][]byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatalf("cannot read fixture %s: %v", name, err)
	}
	var raw map[string]string
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("cannot parse fixture %s: %v", name, err)
	}
	files := map[string][]byte{}
	for key, value := range raw {
		files[key] = []byte(value)
	}
	return files
}

func collectFixture(t *testing.T, name string) *Snapshot {
	t.Helper()
	collector := NewCollector("/")
	collector.Files = loadFixture(t, name)
	collector.IncludeProcesses(false)
	snapshot, err := collector.CollectFromFiles(nil)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	return snapshot
}

func TestFixtures(t *testing.T) {
	cases := []struct {
		fixture     string
		hostname    string
		osName      string
		cores       int
		pressure    bool
		filesystems int
	}{
		{"ubuntu2204", "kve-ubuntu-2204", "Ubuntu 22.04.4 LTS", 2, true, 2},
		{"kylin-v10", "kve-v10-node", "Kylin Linux Advanced Server V10 (Halberd)", 4, false, 2},
		{"kylin-v11", "kve-v11-30", "Kylin Linux Advanced Server V11 (Swan25)", 8, true, 2},
	}
	for _, entry := range cases {
		snapshot := collectFixture(t, entry.fixture)
		if snapshot.Host.Hostname != entry.hostname {
			t.Fatalf("%s hostname = %q", entry.fixture, snapshot.Host.Hostname)
		}
		if snapshot.Host.OS != entry.osName {
			t.Fatalf("%s os = %q", entry.fixture, snapshot.Host.OS)
		}
		if snapshot.CPU.Cores != entry.cores {
			t.Fatalf("%s cores = %d, expected %d", entry.fixture, snapshot.CPU.Cores, entry.cores)
		}
		if snapshot.CPU.UsagePercent <= 0 || snapshot.CPU.UsagePercent >= 100 {
			t.Fatalf("%s cpu usage looks wrong: %f", entry.fixture, snapshot.CPU.UsagePercent)
		}
		if snapshot.Memory.TotalBytes == 0 || snapshot.Memory.UsedPercent <= 0 {
			t.Fatalf("%s memory was not parsed: %+v", entry.fixture, snapshot.Memory)
		}
		if snapshot.Pressure.Available != entry.pressure {
			t.Fatalf("%s pressure availability = %v", entry.fixture, snapshot.Pressure.Available)
		}
		if len(snapshot.Filesystems) != entry.filesystems {
			t.Fatalf("%s filesystems = %d: %+v", entry.fixture, len(snapshot.Filesystems), snapshot.Filesystems)
		}
		if len(snapshot.Disks) == 0 {
			t.Fatalf("%s has no disks", entry.fixture)
		}
		if len(snapshot.Network.Interfaces) != 1 {
			t.Fatalf("%s interfaces = %d", entry.fixture, len(snapshot.Network.Interfaces))
		}
		if snapshot.Network.TCPConnections == 0 {
			t.Fatalf("%s tcp connections were not parsed", entry.fixture)
		}
	}
}

func TestSampleRates(t *testing.T) {
	files := loadFixture(t, "kylin-v11")
	collector := NewCollector("/")
	collector.Files = files
	collector.IncludeProcesses(false)
	first, err := collector.CollectFromFiles(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Warmup {
		t.Fatal("first sample must be marked as warmup")
	}
	files["proc/net/dev"] = []byte(strings.Replace(string(files["proc/net/dev"]), "10000000 50000", "11200000 56000", 1))
	files["proc/diskstats"] = []byte(strings.Replace(string(files["proc/diskstats"]), "20000 0 800000", "22000 0 880000", 1))
	second, err := collector.CollectFromFiles(first)
	if err != nil {
		t.Fatal(err)
	}
	if second.Warmup {
		t.Fatal("second sample must not be a warmup")
	}
	iface := second.Network.Interfaces[0]
	if iface.RxBytesPerSec == nil || *iface.RxBytesPerSec <= 0 {
		t.Fatalf("rx rate was not computed: %+v", iface)
	}
	disk := second.Disks[0]
	if disk.ReadBytesPerSec == nil || *disk.ReadBytesPerSec <= 0 {
		t.Fatalf("disk rate was not computed: %+v", disk)
	}
}

func TestThresholds(t *testing.T) {
	snapshot := &Snapshot{}
	snapshot.CPU.UsagePercent = 90
	snapshot.Memory.TotalBytes = 100
	snapshot.Memory.AvailableBytes = 5
	diskPercent := 95.0
	snapshot.Filesystems = []Filesystem{{Mount: "/", UsedPercent: &diskPercent}}
	ioPercent := 99.0
	snapshot.Disks = []DiskDevice{{Name: "sda", IOUtilPercent: &ioPercent}}
	issues := EvaluateSnapshot(snapshot, Thresholds{
		CPUWarn: 70, CPUCrit: 85, MemAvailWarn: 15, MemAvailCrit: 8,
		DiskWarn: 85, DiskCrit: 90, IOWarn: 80, IOCrit: 95,
	})
	if len(issues) != 4 {
		t.Fatalf("expected 4 issues, got %+v", issues)
	}
	if MaxIssueSeverity(issues) != "critical" {
		t.Fatalf("expected critical severity, got %q", MaxIssueSeverity(issues))
	}
}

func TestPrimaryFilesystemsSkipsReadOnly(t *testing.T) {
	percent := 99.0
	snapshot := &Snapshot{Filesystems: []Filesystem{
		{Mount: "/", Type: "xfs", UsedPercent: &percent},
		{Mount: "/media", Type: "iso9660", UsedPercent: &percent, ReadOnly: true},
		{Mount: "/run", Type: "tmpfs", UsedPercent: &percent},
	}}
	primary := PrimaryFilesystems(snapshot)
	if len(primary) != 1 || primary[0].Mount != "/" {
		t.Fatalf("unexpected primary filesystems %+v", primary)
	}
}

func TestParsePressure(t *testing.T) {
	line := parsePressure("some avg10=1.50 avg60=0.50 avg300=0.10 total=100\nfull avg10=0.50 avg60=0.20 avg300=0.05 total=10\n")
	if line.Some10 != 1.5 || line.Some60 != 0.5 || line.Full10 != 0.5 {
		t.Fatalf("unexpected pressure %+v", line)
	}
}

func TestSkipDevice(t *testing.T) {
	if !skipDevice("loop0") || !skipDevice("ram0") {
		t.Fatal("loop and ram devices must be skipped")
	}
	if skipDevice("sda") || skipDevice("nvme0n1") {
		t.Fatal("real devices must not be skipped")
	}
}
