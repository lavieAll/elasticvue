package parse

import (
	"sort"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/util"
)

type NodeRow struct {
	ID                    string            `json:"id"`
	Name                  string            `json:"name"`
	IP                    string            `json:"ip"`
	Version               string            `json:"version"`
	Roles                 string            `json:"roles"`
	Master                bool              `json:"master"`
	Attributes            map[string]string `json:"attributes"`
	CPUPercent            *float64          `json:"cpuPercent"`
	HeapPercent           *float64          `json:"heapPercent"`
	HeapUsedBytes         *int64            `json:"heapUsedBytes"`
	HeapMaxBytes          *int64            `json:"heapMaxBytes"`
	RAMPercent            *float64          `json:"ramPercent"`
	DiskPercent           *float64          `json:"diskPercent"`
	DiskUsedBytes         *int64            `json:"diskUsedBytes"`
	DiskTotalBytes        *int64            `json:"diskTotalBytes"`
	Shards                *int64            `json:"shards"`
	UptimeMs              *int64            `json:"uptimeMs"`
	Docs                  *int64            `json:"docs"`
	StoreBytes            *int64            `json:"storeBytes"`
	FileDescriptorsOpen   *int64            `json:"fileDescriptorsOpen"`
	FileDescriptorsMax    *int64            `json:"fileDescriptorsMax"`
	FileDescriptorPercent *float64          `json:"fileDescriptorPercent"`
}

type NodeStatsDetails struct {
	UptimeMs   *int64
	Docs       *int64
	StoreBytes *int64
	FD         *int64
	MaxFD      *int64
}

type NodeSpread struct {
	Nodes   int     `json:"nodes"`
	Min     int64   `json:"min"`
	Max     int64   `json:"max"`
	Avg     float64 `json:"avg"`
	Skew    float64 `json:"skew"`
	Busiest string  `json:"busiest"`
}

type MetricPeak struct {
	Value  *float64 `json:"value"`
	Node   string   `json:"node"`
	Detail string   `json:"detail"`
}

type DiskSummary struct {
	UsedBytes  int64    `json:"usedBytes"`
	TotalBytes int64    `json:"totalBytes"`
	Percent    *float64 `json:"percent"`
	AboveLow   int      `json:"aboveLow"`
	AboveHigh  int      `json:"aboveHigh"`
	AboveFlood int      `json:"aboveFlood"`
}

type NodesSummary struct {
	Total             int         `json:"total"`
	MasterEligible    int         `json:"masterEligible"`
	Data              int         `json:"data"`
	Ingest            int         `json:"ingest"`
	ML                int         `json:"ml"`
	Coordinating      int         `json:"coordinating"`
	Versions          []string    `json:"versions"`
	RecentlyRestarted []string    `json:"recentlyRestarted"`
	CPUAvg            *float64    `json:"cpuAvg"`
	CPUPeak           MetricPeak  `json:"cpuPeak"`
	HeapAvg           *float64    `json:"heapAvg"`
	HeapPeak          MetricPeak  `json:"heapPeak"`
	Disk              DiskSummary `json:"disk"`
	Shards            *NodeSpread `json:"shards"`
}

const RecentRestartMs = 60 * 60 * 1000

func UsesLegacyRoles(version, distribution string) bool {
	if distribution == "opensearch" {
		return false
	}
	if version == "" {
		return false
	}
	major := util.MajorVersion(version)
	return major > 0 && major < 5
}

func IsDataNode(roles, version, distribution string) bool {
	if distribution == "opensearch" {
		return strings.ContainsAny(roles, "dw")
	}
	if UsesLegacyRoles(version, distribution) {
		return strings.Contains(roles, "d")
	}
	return strings.ContainsAny(roles, "dshwcf")
}

func IsCoordinatingNode(roles, version, distribution string) bool {
	if roles == "-" {
		return true
	}
	return UsesLegacyRoles(version, distribution) && roles == "c"
}

var roleLabels = []struct {
	role  string
	label string
}{
	{"m", "master"},
	{"v", "voting-only"},
	{"d", "data"},
	{"s", "content"},
	{"h", "hot"},
	{"w", "warm"},
	{"c", "cold"},
	{"f", "frozen"},
	{"i", "ingest"},
	{"l", "ml"},
	{"t", "transform"},
}

var dataTierRoles = []string{"s", "h", "w", "c", "f"}

var openSearchRoleLabels = []struct {
	role  string
	label string
}{
	{"m", "master"},
	{"d", "data"},
	{"w", "warm"},
	{"s", "search"},
	{"i", "ingest"},
}

func RoleLabels(roles, version, distribution string) []string {
	if IsCoordinatingNode(roles, version, distribution) {
		return []string{"coordinating"}
	}
	if distribution == "opensearch" {
		labels := []string{}
		for _, entry := range openSearchRoleLabels {
			if strings.Contains(roles, entry.role) {
				labels = append(labels, entry.label)
			}
		}
		return labels
	}
	labels := []string{}
	hasData := strings.Contains(roles, "d")
	for _, entry := range roleLabels {
		if !strings.Contains(roles, entry.role) {
			continue
		}
		if hasData && containsString(dataTierRoles, entry.role) {
			continue
		}
		labels = append(labels, entry.label)
	}
	return labels
}

func normalizedRoles(node map[string]any, distribution string) string {
	roles := util.StringValue(node["node.role"])
	eligible := util.StringValue(node["master"]) == "*" || util.StringValue(node["master"]) == "m"
	if UsesLegacyRoles(util.StringValue(node["version"]), distribution) && eligible && !strings.Contains(roles, "m") {
		return "m" + roles
	}
	return roles
}

func BuildNodeRows(catNodes []map[string]any, details map[string]NodeStatsDetails, attributes map[string]map[string]string, distribution string) []NodeRow {
	rows := make([]NodeRow, 0, len(catNodes))
	for _, node := range catNodes {
		id := util.StringValue(node["id"])
		row := NodeRow{
			ID:             id,
			Name:           util.StringValue(node["name"]),
			IP:             util.StringValue(node["ip"]),
			Version:        util.StringValue(node["version"]),
			Roles:          normalizedRoles(node, distribution),
			Master:         util.StringValue(node["master"]) == "*",
			Attributes:     attributes[id],
			CPUPercent:     AsNumber(node["cpu"]),
			HeapPercent:    AsNumber(node["heap.percent"]),
			HeapUsedBytes:  asInt64Ptr(node["heap.current"]),
			HeapMaxBytes:   asInt64Ptr(node["heap.max"]),
			RAMPercent:     AsNumber(node["ram.percent"]),
			DiskPercent:    AsNumber(node["disk.used_percent"]),
			DiskUsedBytes:  asInt64Ptr(node["disk.used"]),
			DiskTotalBytes: asInt64Ptr(node["disk.total"]),
			Shards:         asInt64Ptr(node["shards"]),
		}
		if row.Attributes == nil {
			row.Attributes = map[string]string{}
		}
		if row.DiskPercent == nil && row.DiskUsedBytes != nil && row.DiskTotalBytes != nil && *row.DiskTotalBytes > 0 {
			percent := float64(*row.DiskUsedBytes) / float64(*row.DiskTotalBytes) * 100
			rounded := float64(int(percent*10+0.5)) / 10
			row.DiskPercent = &rounded
		}
		if detail, ok := details[id]; ok {
			row.UptimeMs = detail.UptimeMs
			row.Docs = detail.Docs
			row.StoreBytes = detail.StoreBytes
			row.FileDescriptorsOpen = detail.FD
			row.FileDescriptorsMax = detail.MaxFD
			if detail.FD != nil && detail.MaxFD != nil && *detail.MaxFD > 0 {
				percent := float64(*detail.FD) / float64(*detail.MaxFD) * 100
				rounded := float64(int(percent*10+0.5)) / 10
				row.FileDescriptorPercent = &rounded
			}
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(a, b int) bool { return rows[a].Name < rows[b].Name })
	return rows
}

func asInt64Ptr(value any) *int64 {
	if number, ok := util.AnyToInt64(value); ok {
		return &number
	}
	return nil
}

func ParseNodeDetails(body map[string]any) map[string]NodeStatsDetails {
	details := map[string]NodeStatsDetails{}
	nodes := AsMap(body["nodes"])
	for id, rawNode := range nodes {
		node := AsMap(rawNode)
		jvm := AsMap(node["jvm"])
		indices := AsMap(node["indices"])
		docs := AsMap(indices["docs"])
		store := AsMap(indices["store"])
		process := AsMap(node["process"])
		fd := AsMap(process["open_file_descriptors"])
		entry := NodeStatsDetails{
			UptimeMs:   asInt64Ptr(jvm["uptime_in_millis"]),
			Docs:       asInt64Ptr(docs["count"]),
			StoreBytes: asInt64Ptr(store["size_in_bytes"]),
		}
		if value, ok := util.AnyToInt64(process["open_file_descriptors"]); ok {
			entry.FD = &value
		}
		if value, ok := util.AnyToInt64(process["max_file_descriptors"]); ok {
			entry.MaxFD = &value
		}
		if len(fd) > 0 {
			if value, ok := util.AnyToInt64(fd["open_file_descriptors"]); ok {
				entry.FD = &value
			}
		}
		details[id] = entry
	}
	return details
}

func ParseNodeAttributes(body map[string]any) map[string]map[string]string {
	attributes := map[string]map[string]string{}
	nodes := AsMap(body["nodes"])
	for id, rawNode := range nodes {
		node := AsMap(rawNode)
		settings := AsMap(node["settings"])
		nodeSettings := AsMap(settings["node"])
		attr := AsMap(nodeSettings["attr"])
		values := map[string]string{}
		for key, value := range attr {
			values[key] = util.StringValue(value)
		}
		attributes[id] = values
	}
	return attributes
}

func Peak(nodes []NodeRow, key func(NodeRow) *float64, detail func(NodeRow) string) MetricPeak {
	peak := MetricPeak{}
	var best *NodeRow
	for index := range nodes {
		value := key(nodes[index])
		if value == nil {
			continue
		}
		if best == nil || *value > *key(*best) {
			best = &nodes[index]
		}
	}
	if best == nil {
		return peak
	}
	peak.Value = key(*best)
	peak.Node = best.Name
	if detail != nil {
		peak.Detail = detail(*best)
	}
	return peak
}

func average(values []*float64) *float64 {
	var sum float64
	count := 0
	for _, value := range values {
		if value == nil {
			continue
		}
		sum += *value
		count++
	}
	if count == 0 {
		return nil
	}
	avg := sum / float64(count)
	return &avg
}

func BuildNodeSpread(entries []struct {
	Name  string
	Count int64
}) *NodeSpread {
	if len(entries) == 0 {
		return nil
	}
	busiest := entries[0]
	min := entries[0].Count
	var total int64
	for _, entry := range entries {
		total += entry.Count
		if entry.Count < min {
			min = entry.Count
		}
		if entry.Count > busiest.Count {
			busiest = entry
		}
	}
	avg := float64(total) / float64(len(entries))
	skew := 1.0
	if avg > 0 {
		skew = float64(busiest.Count) / avg
	}
	return &NodeSpread{Nodes: len(entries), Min: min, Max: busiest.Count, Avg: avg, Skew: skew, Busiest: busiest.Name}
}

func SummarizeNodes(nodes []NodeRow, watermarks DiskWatermarks, distribution string) NodesSummary {
	summary := NodesSummary{Versions: []string{}, RecentlyRestarted: []string{}}
	versionSet := map[string]bool{}
	for _, node := range nodes {
		summary.Total++
		if strings.Contains(node.Roles, "m") {
			summary.MasterEligible++
		}
		if IsDataNode(node.Roles, node.Version, distribution) {
			summary.Data++
		}
		if strings.Contains(node.Roles, "i") {
			summary.Ingest++
		}
		if strings.Contains(node.Roles, "l") {
			summary.ML++
		}
		if IsCoordinatingNode(node.Roles, node.Version, distribution) {
			summary.Coordinating++
		}
		if node.Version != "" {
			versionSet[node.Version] = true
		}
		if node.UptimeMs != nil && *node.UptimeMs < RecentRestartMs {
			summary.RecentlyRestarted = append(summary.RecentlyRestarted, node.Name)
		}
	}
	for version := range versionSet {
		summary.Versions = append(summary.Versions, version)
	}
	sort.Strings(summary.Versions)

	cpuValues := make([]*float64, 0, len(nodes))
	heapValues := make([]*float64, 0, len(nodes))
	for _, node := range nodes {
		cpuValues = append(cpuValues, node.CPUPercent)
		heapValues = append(heapValues, node.HeapPercent)
	}
	summary.CPUAvg = average(cpuValues)
	summary.HeapAvg = average(heapValues)
	summary.CPUPeak = Peak(nodes, func(node NodeRow) *float64 { return node.CPUPercent }, nil)
	summary.HeapPeak = Peak(nodes, func(node NodeRow) *float64 { return node.HeapPercent }, func(node NodeRow) string {
		if node.HeapUsedBytes == nil || node.HeapMaxBytes == nil {
			return ""
		}
		return util.PrettyBytes(*node.HeapUsedBytes) + " / " + util.PrettyBytes(*node.HeapMaxBytes)
	})

	dataNodes := []NodeRow{}
	for _, node := range nodes {
		if IsDataNode(node.Roles, node.Version, distribution) {
			dataNodes = append(dataNodes, node)
		}
	}
	diskNodes := dataNodes
	if len(diskNodes) == 0 {
		diskNodes = nodes
	}
	for _, node := range diskNodes {
		if node.DiskUsedBytes != nil {
			summary.Disk.UsedBytes += *node.DiskUsedBytes
		}
		if node.DiskTotalBytes != nil {
			summary.Disk.TotalBytes += *node.DiskTotalBytes
		}
		if node.DiskPercent == nil {
			continue
		}
		percent := *node.DiskPercent
		switch {
		case watermarks.FloodPercent != nil && percent >= *watermarks.FloodPercent:
			summary.Disk.AboveFlood++
		case watermarks.HighPercent != nil && percent >= *watermarks.HighPercent:
			summary.Disk.AboveHigh++
		case watermarks.LowPercent != nil && percent >= *watermarks.LowPercent:
			summary.Disk.AboveLow++
		}
	}
	if summary.Disk.TotalBytes > 0 {
		percent := float64(summary.Disk.UsedBytes) / float64(summary.Disk.TotalBytes) * 100
		summary.Disk.Percent = &percent
	}

	entries := []struct {
		Name  string
		Count int64
	}{}
	for _, node := range dataNodes {
		if node.Shards == nil {
			continue
		}
		entries = append(entries, struct {
			Name  string
			Count int64
		}{node.Name, *node.Shards})
	}
	summary.Shards = BuildNodeSpread(entries)
	return summary
}
