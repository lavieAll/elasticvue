package parse

import (
	"encoding/json"
	"testing"
)

func baseAttentionInput() AttentionInput {
	watermarks := DefaultDiskWatermarks()
	return AttentionInput{
		Health: map[string]any{
			"status":                    "green",
			"unassigned_shards":         json.Number("0"),
			"unassigned_primary_shards": json.Number("0"),
			"number_of_data_nodes":      json.Number("3"),
		},
		Watermarks:               watermarks,
		AllocationEnable:         "all",
		NodesMonitoringAvailable: true,
	}
}

func TestDetectFindingsHealthyCluster(t *testing.T) {
	findings := DetectFindings(baseAttentionInput())
	if len(findings) != 0 {
		t.Fatalf("expected no findings, got %+v", findings)
	}
}

func TestDetectUnassignedPrimaries(t *testing.T) {
	input := baseAttentionInput()
	input.Health = map[string]any{
		"status":                    "red",
		"unassigned_shards":         json.Number("2"),
		"unassigned_primary_shards": json.Number("1"),
		"number_of_data_nodes":      json.Number("3"),
	}
	findings := DetectFindings(input)
	if len(findings) < 2 {
		t.Fatalf("expected primary and replica findings, got %+v", findings)
	}
	if findings[0].Severity != "critical" || findings[0].ID != "unassigned-primaries" {
		t.Fatalf("unexpected first finding %+v", findings[0])
	}
}

func TestDetectUnassignedReplicasSingleNode(t *testing.T) {
	input := baseAttentionInput()
	input.Health = map[string]any{
		"status":                    "yellow",
		"unassigned_shards":         json.Number("1"),
		"unassigned_primary_shards": json.Number("0"),
		"number_of_data_nodes":      json.Number("1"),
	}
	findings := DetectFindings(input)
	if len(findings) != 1 || findings[0].Severity != "warning" {
		t.Fatalf("unexpected findings %+v", findings)
	}
	if findings[0].Detail != "only one data node is available, replicas cannot be allocated" {
		t.Fatalf("unexpected detail %q", findings[0].Detail)
	}
}

func TestDetectDiskWatermark(t *testing.T) {
	input := baseAttentionInput()
	percent := 93.0
	input.Nodes = []NodeRow{{Name: "node-a", DiskPercent: &percent}}
	findings := DetectFindings(input)
	if len(findings) != 1 || findings[0].ID != "disk-watermark:node-a" {
		t.Fatalf("unexpected findings %+v", findings)
	}
	if findings[0].Severity != "warning" {
		t.Fatalf("high watermark must be a warning, got %q", findings[0].Severity)
	}
}

func TestDetectFloodStage(t *testing.T) {
	input := baseAttentionInput()
	percent := 97.0
	input.Nodes = []NodeRow{{Name: "node-a", DiskPercent: &percent}}
	findings := DetectFindings(input)
	if findings[0].Severity != "critical" || findings[0].ID != "disk-flood:node-a" {
		t.Fatalf("unexpected findings %+v", findings)
	}
}

func TestDetectAllocationDisabled(t *testing.T) {
	input := baseAttentionInput()
	input.AllocationEnable = "none"
	findings := DetectFindings(input)
	if len(findings) != 1 || findings[0].ID != "allocation-disabled" {
		t.Fatalf("unexpected findings %+v", findings)
	}
}

func TestDetectIndexBlocks(t *testing.T) {
	input := baseAttentionInput()
	input.IndexBlocks = []IndexBlock{{Index: "logs", Kinds: []string{"read_only"}}}
	findings := DetectFindings(input)
	if len(findings) != 1 || findings[0].Severity != "critical" {
		t.Fatalf("read only indices must be critical: %+v", findings)
	}
}

func TestDetectPendingTasks(t *testing.T) {
	input := baseAttentionInput()
	input.Pending = PendingTaskInfo{Count: 3, OldestAgeMs: 60_000}
	findings := DetectFindings(input)
	if len(findings) != 1 || findings[0].ID != "pending-tasks" {
		t.Fatalf("unexpected findings %+v", findings)
	}
}

func TestDetectMixedVersions(t *testing.T) {
	input := baseAttentionInput()
	input.Stats = map[string]any{
		"nodes": map[string]any{"versions": []any{"7.10.2", "7.9.0"}},
	}
	findings := DetectFindings(input)
	if len(findings) != 1 || findings[0].ID != "mixed-versions" {
		t.Fatalf("unexpected findings %+v", findings)
	}
}

func TestSeverityHelpers(t *testing.T) {
	if MaxSeverity([]Finding{{Severity: "warning"}, {Severity: "critical"}}) != "critical" {
		t.Fatal("critical must be the max severity")
	}
	if !SeverityAtLeast("critical", "warning") {
		t.Fatal("critical must satisfy a warning threshold")
	}
	if SeverityAtLeast("warning", "critical") {
		t.Fatal("warning must not satisfy a critical threshold")
	}
	if SumRejected(map[string]any{"nodes": map[string]any{"a": map[string]any{"thread_pool": map[string]any{"search": map[string]any{"rejected": json.Number("2")}}}}}) != 2 {
		t.Fatal("rejections must be summed")
	}
	if SumBreakerTrips(map[string]any{"nodes": map[string]any{"a": map[string]any{"breakers": map[string]any{"parent": map[string]any{"tripped": json.Number("3")}}}}}) != 3 {
		t.Fatal("breaker trips must be summed")
	}
}
