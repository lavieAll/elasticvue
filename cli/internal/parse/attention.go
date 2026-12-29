package parse

import (
	"fmt"
	"math"
	"sort"

	"github.com/lavieAll/elasticvue/cli/internal/util"
)

const (
	PendingTasksFetchThreshold = 5
	PendingTaskAgeMs           = 30_000
	HeapPressurePercent        = 85
	FDWarnPercent              = 90
)

type Finding struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Detail   string `json:"detail,omitempty"`
	Action   string `json:"action,omitempty"`
}

type AttentionInput struct {
	Health                   map[string]any
	Stats                    map[string]any
	Nodes                    []NodeRow
	UnhealthyIndices         []string
	Watermarks               DiskWatermarks
	AllocationEnable         string
	IndexBlocks              []IndexBlock
	Pending                  PendingTaskInfo
	NodesMonitoringAvailable bool
	RejectedTotal            int64
	BreakerTotal             int64
}

var severityRank = map[string]int{"critical": 0, "warning": 1, "info": 2}

func dataNodeCount(health, stats map[string]any) *int64 {
	if health != nil {
		if value, ok := util.AnyToInt64(health["number_of_data_nodes"]); ok {
			return &value
		}
	}
	if stats != nil {
		nodes := AsMap(stats["nodes"])
		count := AsMap(nodes["count"])
		if value, ok := util.AnyToInt64(count["data"]); ok {
			return &value
		}
		if value, ok := util.AnyToInt64(count["total"]); ok {
			return &value
		}
	}
	return nil
}

func DetectFindings(input AttentionInput) []Finding {
	findings := []Finding{}
	health := input.Health

	if health != nil {
		unassigned, _ := util.AnyToInt64(health["unassigned_shards"])
		status := util.StringValue(health["status"])
		if unassigned > 0 {
			primaries, hasPrimaries := util.AnyToInt64(health["unassigned_primary_shards"])
			switch {
			case !hasPrimaries && status == "red":
				findings = append(findings, Finding{
					ID:       "unassigned-primaries",
					Severity: "critical",
					Title:    "unassigned primary shards",
					Summary:  "cluster status is red and the primary shard count is unavailable",
					Detail:   "check shard allocation and node availability",
					Action:   "shards",
				})
			case hasPrimaries && primaries > 0:
				findings = append(findings, Finding{
					ID:       "unassigned-primaries",
					Severity: "critical",
					Title:    "unassigned primary shards",
					Summary:  fmt.Sprintf("%d primary shards are unassigned", primaries),
					Detail:   "writes to affected indices are failing",
					Action:   "shards",
				})
				if replicas := unassigned - primaries; replicas > 0 {
					findings = append(findings, Finding{
						ID:       "unassigned-replicas",
						Severity: "warning",
						Title:    "unassigned replica shards",
						Summary:  fmt.Sprintf("%d replica shards are unassigned", replicas),
						Detail:   "redundancy is reduced until the replicas are allocated",
						Action:   "shards",
					})
				}
			case hasPrimaries:
				if replicas := unassigned - primaries; replicas > 0 {
					summary := fmt.Sprintf("%d replica shards are unassigned", replicas)
					detail := "redundancy is reduced until the replicas are allocated"
					if count := dataNodeCount(health, input.Stats); count != nil && *count <= 1 {
						detail = "only one data node is available, replicas cannot be allocated"
					}
					findings = append(findings, Finding{
						ID:       "unassigned-replicas",
						Severity: "warning",
						Title:    "unassigned replica shards",
						Summary:  summary,
						Detail:   detail,
						Action:   "shards",
					})
				}
			}
		}
	}

	if len(input.IndexBlocks) > 0 {
		readOnly := 0
		allowDelete := false
		for _, block := range input.IndexBlocks {
			for _, kind := range block.Kinds {
				if len(kind) >= 9 && kind[:9] == "read_only" {
					readOnly++
				}
				if kind == "read_only_allow_delete" {
					allowDelete = true
				}
			}
		}
		first := input.IndexBlocks[0].Index
		severity := "warning"
		title := "indices have write blocks"
		summary := fmt.Sprintf("%d indices have write blocks, for example %s", len(input.IndexBlocks), first)
		if readOnly > 0 {
			severity = "critical"
			title = "indices are read-only"
			summary = fmt.Sprintf("%d indices are read-only, for example %s", readOnly, first)
		}
		detail := "check index.blocks settings"
		if allowDelete {
			detail = "read_only_allow_delete is usually set by the disk flood stage watermark"
		}
		findings = append(findings, Finding{
			ID:       "index-blocks",
			Severity: severity,
			Title:    title,
			Summary:  summary,
			Detail:   detail,
			Action:   "indices",
		})
	}

	for _, node := range input.Nodes {
		if node.DiskPercent == nil {
			continue
		}
		percent := *node.DiskPercent
		switch {
		case input.Watermarks.FloodPercent != nil && percent >= *input.Watermarks.FloodPercent:
			findings = append(findings, Finding{
				ID:       "disk-flood:" + node.Name,
				Severity: "critical",
				Title:    "disk flood stage reached",
				Summary:  fmt.Sprintf("node %s uses %.1f%% disk, flood stage is %s", node.Name, percent, input.Watermarks.Flood),
				Detail:   "indices on this node are forced read-only, free disk space or add capacity",
				Action:   "nodes",
			})
		case input.Watermarks.HighPercent != nil && percent >= *input.Watermarks.HighPercent:
			findings = append(findings, Finding{
				ID:       "disk-watermark:" + node.Name,
				Severity: "warning",
				Title:    "disk above high watermark",
				Summary:  fmt.Sprintf("node %s uses %.1f%% disk, high watermark is %s", node.Name, percent, input.Watermarks.High),
				Detail:   "shards may not be allocated to this node",
				Action:   "nodes",
			})
		case input.Watermarks.LowPercent != nil && percent >= *input.Watermarks.LowPercent:
			findings = append(findings, Finding{
				ID:       "disk-watermark:" + node.Name,
				Severity: "warning",
				Title:    "disk above low watermark",
				Summary:  fmt.Sprintf("node %s uses %.1f%% disk, low watermark is %s", node.Name, percent, input.Watermarks.Low),
				Detail:   "the node is close to the allocation high watermark",
				Action:   "nodes",
			})
		}
	}

	allocation := input.AllocationEnable
	if allocation == "" {
		allocation = "all"
	}
	if allocation != "all" {
		findings = append(findings, Finding{
			ID:       "allocation-disabled",
			Severity: "warning",
			Title:    "shard allocation is restricted",
			Summary:  fmt.Sprintf("cluster.routing.allocation.enable is %s", allocation),
			Detail:   "unassigned shards will not be allocated until allocation is re-enabled",
			Action:   "shards",
		})
	}

	if input.Pending.Count > 0 && input.Pending.OldestAgeMs >= PendingTaskAgeMs {
		findings = append(findings, Finding{
			ID:       "pending-tasks",
			Severity: "warning",
			Title:    "pending cluster tasks",
			Summary:  fmt.Sprintf("%d pending tasks, oldest waiting %s", input.Pending.Count, util.FormatDuration(input.Pending.OldestAgeMs)),
			Detail:   "the master node is slow to apply cluster state changes",
		})
	}

	for _, node := range input.Nodes {
		if node.FileDescriptorPercent == nil || *node.FileDescriptorPercent < FDWarnPercent {
			continue
		}
		findings = append(findings, Finding{
			ID:       "file-descriptors:" + node.Name,
			Severity: "warning",
			Title:    "file descriptors nearly exhausted",
			Summary:  fmt.Sprintf("node %s uses %.1f%% of available file descriptors", node.Name, *node.FileDescriptorPercent),
			Detail:   "increase the file descriptor limit for the elasticsearch user",
			Action:   "nodes",
		})
	}

	if input.Stats != nil {
		nodes := AsMap(input.Stats["nodes"])
		versions := []string{}
		if rawVersions, ok := nodes["versions"].([]any); ok {
			for _, version := range rawVersions {
				versions = append(versions, util.StringValue(version))
			}
		}
		if len(versions) > 1 {
			sort.Strings(versions)
			findings = append(findings, Finding{
				ID:       "mixed-versions",
				Severity: "info",
				Title:    "mixed node versions",
				Summary:  fmt.Sprintf("cluster runs several versions: %s", joinComma(versions)),
				Detail:   "finish the rolling upgrade to avoid incompatibilities",
				Action:   "nodes",
			})
		}
	}

	if input.RejectedTotal > 0 {
		findings = append(findings, Finding{
			ID:       "rejections",
			Severity: "info",
			Title:    "thread pool rejections since node start",
			Summary:  fmt.Sprintf("%d thread pool rejections were recorded", input.RejectedTotal),
			Detail:   "check queue capacity and thread pool sizes, values are cumulative since node start",
			Action:   "nodes",
		})
	}
	if input.BreakerTotal > 0 {
		findings = append(findings, Finding{
			ID:       "breakers",
			Severity: "info",
			Title:    "circuit breaker trips since node start",
			Summary:  fmt.Sprintf("%d circuit breaker trips were recorded", input.BreakerTotal),
			Detail:   "reduce request size or increase heap, values are cumulative since node start",
			Action:   "nodes",
		})
	}

	for _, node := range input.Nodes {
		if node.HeapPercent == nil || *node.HeapPercent < HeapPressurePercent {
			continue
		}
		findings = append(findings, Finding{
			ID:       "jvm-pressure:" + node.Name,
			Severity: "warning",
			Title:    "jvm heap pressure",
			Summary:  fmt.Sprintf("node %s heap usage is %.1f%%, above %d%%", node.Name, *node.HeapPercent, HeapPressurePercent),
			Detail:   "a single sample cannot confirm sustained pressure, use 'esctl nodes watch' to observe",
			Action:   "nodes",
		})
	}

	if !input.NodesMonitoringAvailable && input.Stats != nil {
		nodes := AsMap(input.Stats["nodes"])
		count := AsMap(nodes["count"])
		expected, _ := util.AnyToInt64(count["total"])
		findings = append(findings, Finding{
			ID:       "monitoring",
			Severity: "info",
			Title:    "node monitoring is unavailable",
			Summary:  fmt.Sprintf("observed %d of %d expected nodes", len(input.Nodes), expected),
			Detail:   "node stats are not available on this cluster, probably serverless",
		})
	}

	sort.SliceStable(findings, func(a, b int) bool {
		left := severityRank[findings[a].Severity]
		right := severityRank[findings[b].Severity]
		if left != right {
			return left < right
		}
		return findings[a].ID < findings[b].ID
	})
	return findings
}

func joinComma(values []string) string {
	result := ""
	for index, value := range values {
		if index > 0 {
			result += ", "
		}
		result += value
	}
	return result
}

func MaxSeverity(findings []Finding) string {
	best := ""
	for _, finding := range findings {
		if best == "" || severityRank[finding.Severity] < severityRank[best] {
			best = finding.Severity
		}
	}
	return best
}

func SeverityAtLeast(severity, threshold string) bool {
	if severity == "" {
		return false
	}
	rank, ok := severityRank[severity]
	if !ok {
		return false
	}
	required, ok := severityRank[threshold]
	if !ok {
		return false
	}
	return rank <= required
}

func SumRejected(nodeStats map[string]any) int64 {
	var total int64
	nodes := AsMap(nodeStats["nodes"])
	for _, rawNode := range nodes {
		node := AsMap(rawNode)
		pools := AsMap(node["thread_pool"])
		for _, rawPool := range pools {
			pool := AsMap(rawPool)
			value, _ := util.AnyToInt64(pool["rejected"])
			total += value
		}
	}
	return total
}

func SumBreakerTrips(nodeStats map[string]any) int64 {
	var total int64
	nodes := AsMap(nodeStats["nodes"])
	for _, rawNode := range nodes {
		node := AsMap(rawNode)
		breakers := AsMap(node["breakers"])
		for _, rawBreaker := range breakers {
			breaker := AsMap(rawBreaker)
			value, _ := util.AnyToInt64(breaker["tripped"])
			total += value
		}
	}
	return total
}

func RoundPercent(value float64) float64 {
	return math.Round(value*10) / 10
}
