package parse

import "testing"

func sampleShards() []map[string]any {
	return []map[string]any{
		{"index": "logs", "shard": "0", "prirep": "p", "state": "STARTED", "node": "node-a", "docs": "10", "store": "1024"},
		{"index": "logs", "shard": "0", "prirep": "r", "state": "UNASSIGNED", "node": "", "unassigned.reason": "NODE_LEFT"},
		{"index": "metrics", "shard": "1", "prirep": "p", "state": "INITIALIZING", "node": "node-b", "store": "2048"},
	}
}

func TestParseAndSummarizeShards(t *testing.T) {
	shards := ParseShards(sampleShards())
	summary := SummarizeShards(shards, []string{"node-a", "node-b"})
	if summary.Total != 3 || summary.Primaries != 2 || summary.Replicas != 1 {
		t.Fatalf("unexpected counts %+v", summary)
	}
	if summary.Unassigned != 1 || summary.UnassignedPrimaries != 0 {
		t.Fatalf("unexpected unassigned counts %+v", summary)
	}
	if len(summary.UnassignedReasons) != 1 || summary.UnassignedReasons[0].Reason != "NODE_LEFT" {
		t.Fatalf("unexpected reasons %+v", summary.UnassignedReasons)
	}
	if summary.Initializing != 1 {
		t.Fatalf("unexpected initializing %+v", summary.Initializing)
	}
	if summary.Largest == nil || summary.Largest.Bytes != 1024 {
		t.Fatalf("unexpected largest shard %+v", summary.Largest)
	}
	if summary.Spread == nil || summary.Spread.Nodes != 2 {
		t.Fatalf("unexpected spread %+v", summary.Spread)
	}
}

func TestUnassignedPrimaryIsCritical(t *testing.T) {
	primary := Shard{Index: "logs", Shard: "0", Prirep: "p", State: "UNASSIGNED"}
	if severity := ShardSeverity(primary); severity != "critical" {
		t.Fatalf("unassigned primary must be critical, got %q", severity)
	}
	replica := Shard{Index: "logs", Shard: "0", Prirep: "r", State: "UNASSIGNED"}
	if severity := ShardSeverity(replica); severity != "warning" {
		t.Fatalf("unassigned replica must be warning, got %q", severity)
	}
	started := Shard{Index: "logs", Shard: "0", Prirep: "p", State: "STARTED", Node: "a"}
	if severity := ShardSeverity(started); severity != "" {
		t.Fatalf("started shard must be healthy, got %q", severity)
	}
}

func TestProblemShardsSortsBySeverity(t *testing.T) {
	shards := ParseShards([]map[string]any{
		{"index": "a", "shard": "0", "prirep": "r", "state": "UNASSIGNED"},
		{"index": "b", "shard": "0", "prirep": "p", "state": "UNASSIGNED"},
		{"index": "c", "shard": "0", "prirep": "p", "state": "STARTED", "node": "n"},
	})
	problems := ProblemShards(shards)
	if len(problems) != 2 {
		t.Fatalf("expected two problems, got %d", len(problems))
	}
	if problems[0].Index != "b" {
		t.Fatalf("critical shard must come first: %+v", problems)
	}
}

func TestRelocationTarget(t *testing.T) {
	shard := Shard{State: "RELOCATING", Node: "node-a -> node-b"}
	if target := RelocationTarget(shard); target != "node-b" {
		t.Fatalf("unexpected target %q", target)
	}
	if node := ShardNodeName(shard); node != "node-a" {
		t.Fatalf("unexpected node %q", node)
	}
}
