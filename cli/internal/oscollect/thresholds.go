package oscollect

import "fmt"

type Thresholds struct {
	CPUWarn      float64
	CPUCrit      float64
	MemAvailWarn float64
	MemAvailCrit float64
	DiskWarn     float64
	DiskCrit     float64
	IOWarn       float64
	IOCrit       float64
}

type Issue struct {
	ID       string  `json:"id"`
	Severity string  `json:"severity"`
	Metric   string  `json:"metric"`
	Value    float64 `json:"value"`
	Message  string  `json:"message"`
}

func EvaluateSnapshot(snapshot *Snapshot, thresholds Thresholds) []Issue {
	issues := []Issue{}
	if thresholds.CPUCrit > 0 && snapshot.CPU.UsagePercent >= thresholds.CPUCrit {
		issues = append(issues, Issue{
			ID: "cpu", Severity: "critical", Metric: "cpuUsagePercent",
			Value:   snapshot.CPU.UsagePercent,
			Message: fmt.Sprintf("cpu usage is %.1f%%, above critical threshold %.0f%%", snapshot.CPU.UsagePercent, thresholds.CPUCrit),
		})
	} else if thresholds.CPUWarn > 0 && snapshot.CPU.UsagePercent >= thresholds.CPUWarn {
		issues = append(issues, Issue{
			ID: "cpu", Severity: "warning", Metric: "cpuUsagePercent",
			Value:   snapshot.CPU.UsagePercent,
			Message: fmt.Sprintf("cpu usage is %.1f%%, above warning threshold %.0f%%", snapshot.CPU.UsagePercent, thresholds.CPUWarn),
		})
	}

	availablePercent := 100.0
	if snapshot.Memory.TotalBytes > 0 {
		availablePercent = float64(snapshot.Memory.AvailableBytes) / float64(snapshot.Memory.TotalBytes) * 100
	}
	if thresholds.MemAvailCrit > 0 && availablePercent <= thresholds.MemAvailCrit {
		issues = append(issues, Issue{
			ID: "memory", Severity: "critical", Metric: "memoryAvailablePercent",
			Value:   round2(availablePercent),
			Message: fmt.Sprintf("available memory is %.1f%%, below critical threshold %.0f%%", availablePercent, thresholds.MemAvailCrit),
		})
	} else if thresholds.MemAvailWarn > 0 && availablePercent <= thresholds.MemAvailWarn {
		issues = append(issues, Issue{
			ID: "memory", Severity: "warning", Metric: "memoryAvailablePercent",
			Value:   round2(availablePercent),
			Message: fmt.Sprintf("available memory is %.1f%%, below warning threshold %.0f%%", availablePercent, thresholds.MemAvailWarn),
		})
	}

	for _, filesystem := range snapshot.Filesystems {
		if filesystem.UsedPercent == nil {
			continue
		}
		percent := *filesystem.UsedPercent
		if thresholds.DiskCrit > 0 && percent >= thresholds.DiskCrit {
			issues = append(issues, Issue{
				ID: "disk:" + filesystem.Mount, Severity: "critical", Metric: "diskUsedPercent",
				Value:   percent,
				Message: fmt.Sprintf("filesystem %s is %.1f%% full, above critical threshold %.0f%%", filesystem.Mount, percent, thresholds.DiskCrit),
			})
		} else if thresholds.DiskWarn > 0 && percent >= thresholds.DiskWarn {
			issues = append(issues, Issue{
				ID: "disk:" + filesystem.Mount, Severity: "warning", Metric: "diskUsedPercent",
				Value:   percent,
				Message: fmt.Sprintf("filesystem %s is %.1f%% full, above warning threshold %.0f%%", filesystem.Mount, percent, thresholds.DiskWarn),
			})
		}
	}

	for _, disk := range snapshot.Disks {
		if disk.IOUtilPercent == nil {
			continue
		}
		percent := *disk.IOUtilPercent
		if thresholds.IOCrit > 0 && percent >= thresholds.IOCrit {
			issues = append(issues, Issue{
				ID: "io:" + disk.Name, Severity: "critical", Metric: "ioUtilPercent",
				Value:   round2(percent),
				Message: fmt.Sprintf("device %s io utilization is %.1f%%, above critical threshold %.0f%%", disk.Name, percent, thresholds.IOCrit),
			})
		} else if thresholds.IOWarn > 0 && percent >= thresholds.IOWarn {
			issues = append(issues, Issue{
				ID: "io:" + disk.Name, Severity: "warning", Metric: "ioUtilPercent",
				Value:   round2(percent),
				Message: fmt.Sprintf("device %s io utilization is %.1f%%, above warning threshold %.0f%%", disk.Name, percent, thresholds.IOWarn),
			})
		}
	}
	return issues
}

func MaxIssueSeverity(issues []Issue) string {
	best := ""
	rank := map[string]int{"critical": 0, "warning": 1}
	for _, issue := range issues {
		value, ok := rank[issue.Severity]
		if !ok {
			continue
		}
		if best == "" || value < rank[best] {
			best = issue.Severity
		}
	}
	return best
}
