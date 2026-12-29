package parse

import (
	"sort"
	"strconv"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/util"
)

const OversizedShardBytes = 50 * 1024 * 1024 * 1024

type Shard struct {
	Index  string `json:"index"`
	Shard  string `json:"shard"`
	Prirep string `json:"prirep"`
	State  string `json:"state"`
	Node   string `json:"node"`
	Docs   string `json:"docs"`
	Store  string `json:"store"`
	Reason string `json:"reason"`
}

type ShardReason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type LargestShard struct {
	Index  string `json:"index"`
	Shard  string `json:"shard"`
	Prirep string `json:"prirep"`
	Bytes  int64  `json:"bytes"`
}

type ShardsSummary struct {
	Total               int           `json:"total"`
	Primaries           int           `json:"primaries"`
	Replicas            int           `json:"replicas"`
	Indices             int           `json:"indices"`
	Initializing        int           `json:"initializing"`
	Relocating          int           `json:"relocating"`
	Unassigned          int           `json:"unassigned"`
	UnassignedPrimaries int           `json:"unassignedPrimaries"`
	UnassignedReasons   []ShardReason `json:"unassignedReasons"`
	Spread              *NodeSpread   `json:"spread"`
	Largest             *LargestShard `json:"largest"`
	AvgPrimaryBytes     *int64        `json:"avgPrimaryBytes"`
	Oversized           int           `json:"oversized"`
}

func ParseShards(rows []map[string]any) []Shard {
	shards := make([]Shard, 0, len(rows))
	for _, row := range rows {
		shards = append(shards, Shard{
			Index:  util.StringValue(row["index"]),
			Shard:  util.StringValue(row["shard"]),
			Prirep: util.StringValue(row["prirep"]),
			State:  util.StringValue(row["state"]),
			Node:   util.StringValue(row["node"]),
			Docs:   util.StringValue(row["docs"]),
			Store:  util.StringValue(row["store"]),
			Reason: util.StringValue(row["unassigned.reason"]),
		})
	}
	return shards
}

func ShardNodeName(shard Shard) string {
	if shard.Node == "" {
		return ""
	}
	parts := strings.SplitN(shard.Node, " -> ", 2)
	return strings.TrimSpace(parts[0])
}

func RelocationTarget(shard Shard) string {
	if shard.State != "RELOCATING" || !strings.Contains(shard.Node, " -> ") {
		return ""
	}
	parts := strings.SplitN(shard.Node, " -> ", 2)
	return strings.TrimSpace(parts[1])
}

func IsUnassigned(shard Shard) bool {
	return shard.State == "UNASSIGNED" || shard.Node == ""
}

func ShardSeverity(shard Shard) string {
	if IsUnassigned(shard) {
		if shard.Prirep == "p" {
			return "critical"
		}
		return "warning"
	}
	if shard.State == "INITIALIZING" || shard.State == "RELOCATING" {
		return "moving"
	}
	return ""
}

var severityOrder = map[string]int{"critical": 0, "warning": 1, "moving": 2}

func ProblemShards(shards []Shard) []Shard {
	problems := make([]Shard, 0, len(shards))
	for _, shard := range shards {
		if ShardSeverity(shard) == "" {
			continue
		}
		problems = append(problems, shard)
	}
	sort.Slice(problems, func(a, b int) bool {
		left := severityOrder[ShardSeverity(problems[a])]
		right := severityOrder[ShardSeverity(problems[b])]
		if left != right {
			return left < right
		}
		if problems[a].Index != problems[b].Index {
			return problems[a].Index < problems[b].Index
		}
		leftShard, _ := strconv.Atoi(problems[a].Shard)
		rightShard, _ := strconv.Atoi(problems[b].Shard)
		return leftShard < rightShard
	})
	return problems
}

func SummarizeShards(shards []Shard, dataNodeNames []string) ShardsSummary {
	perNode := map[string]int64{}
	for _, name := range dataNodeNames {
		perNode[name] = 0
	}
	reasons := map[string]int{}
	indices := map[string]bool{}
	summary := ShardsSummary{}
	var primaryBytes int64
	var startedPrimaries int64

	for _, shard := range shards {
		indices[shard.Index] = true
		if shard.Prirep == "p" {
			summary.Primaries++
		}
		if IsUnassigned(shard) {
			summary.Unassigned++
			if shard.Prirep == "p" {
				summary.UnassignedPrimaries++
			}
			reason := shard.Reason
			if reason == "" {
				reason = "UNKNOWN"
			}
			reasons[reason]++
			continue
		}
		if node := ShardNodeName(shard); node != "" {
			perNode[node]++
		}
		if shard.State == "INITIALIZING" {
			summary.Initializing++
		}
		if shard.State == "RELOCATING" {
			summary.Relocating++
		}
		if shard.State != "STARTED" && shard.State != "RELOCATING" {
			continue
		}
		bytes, ok := util.AnyToInt64(shard.Store)
		if !ok {
			continue
		}
		if bytes > OversizedShardBytes {
			summary.Oversized++
		}
		if shard.Prirep == "p" {
			primaryBytes += bytes
			startedPrimaries++
		}
		if summary.Largest == nil || bytes > summary.Largest.Bytes {
			summary.Largest = &LargestShard{Index: shard.Index, Shard: shard.Shard, Prirep: shard.Prirep, Bytes: bytes}
		}
	}

	summary.Total = len(shards)
	summary.Replicas = len(shards) - summary.Primaries
	summary.Indices = len(indices)

	for reason, count := range reasons {
		summary.UnassignedReasons = append(summary.UnassignedReasons, ShardReason{Reason: reason, Count: count})
	}
	sort.Slice(summary.UnassignedReasons, func(a, b int) bool {
		if summary.UnassignedReasons[a].Count != summary.UnassignedReasons[b].Count {
			return summary.UnassignedReasons[a].Count > summary.UnassignedReasons[b].Count
		}
		return summary.UnassignedReasons[a].Reason < summary.UnassignedReasons[b].Reason
	})

	entries := []struct {
		Name  string
		Count int64
	}{}
	for name, count := range perNode {
		entries = append(entries, struct {
			Name  string
			Count int64
		}{name, count})
	}
	sort.Slice(entries, func(a, b int) bool { return entries[a].Name < entries[b].Name })
	summary.Spread = BuildNodeSpread(entries)
	if startedPrimaries > 0 {
		avg := primaryBytes / startedPrimaries
		summary.AvgPrimaryBytes = &avg
	}
	return summary
}
