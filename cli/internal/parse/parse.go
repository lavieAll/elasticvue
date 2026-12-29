package parse

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/util"
)

type DiskWatermarks struct {
	Low          string   `json:"low"`
	High         string   `json:"high"`
	Flood        string   `json:"flood"`
	LowPercent   *float64 `json:"lowPercent"`
	HighPercent  *float64 `json:"highPercent"`
	FloodPercent *float64 `json:"floodPercent"`
}

func DefaultDiskWatermarks() DiskWatermarks {
	low := 85.0
	high := 90.0
	flood := 95.0
	return DiskWatermarks{
		Low:          "85%",
		High:         "90%",
		Flood:        "95%",
		LowPercent:   &low,
		HighPercent:  &high,
		FloodPercent: &flood,
	}
}

func Flatten(value map[string]any) map[string]any {
	out := map[string]any{}
	var walk func(prefix string, current any)
	walk = func(prefix string, current any) {
		switch node := current.(type) {
		case map[string]any:
			for key, child := range node {
				next := key
				if prefix != "" {
					next = prefix + "." + key
				}
				walk(next, child)
			}
		default:
			if prefix != "" {
				out[prefix] = current
			}
		}
	}
	walk("", value)
	return out
}

func FlatClusterSettings(body map[string]any) (map[string]any, map[string]any, map[string]any) {
	flattenSection := func(key string) map[string]any {
		section, ok := body[key].(map[string]any)
		if !ok {
			return map[string]any{}
		}
		return Flatten(section)
	}
	return flattenSection("persistent"), flattenSection("transient"), flattenSection("defaults")
}

func PickSetting(values ...any) any {
	for _, value := range values {
		if value == nil {
			continue
		}
		if text, ok := value.(string); ok && text == "" {
			continue
		}
		return value
	}
	return nil
}

func ParseWatermarkPercent(value any) *float64 {
	switch v := value.(type) {
	case nil:
		return nil
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return nil
		}
		return &f
	case float64:
		return &v
	case string:
		trimmed := strings.TrimSpace(v)
		if !strings.HasSuffix(trimmed, "%") {
			return nil
		}
		f, err := strconv.ParseFloat(strings.TrimSuffix(trimmed, "%"), 64)
		if err != nil {
			return nil
		}
		return &f
	default:
		return nil
	}
}

func ParseDiskWatermarks(body map[string]any) DiskWatermarks {
	defaults := DefaultDiskWatermarks()
	if body == nil {
		return defaults
	}
	persistent, transient, def := FlatClusterSettings(body)
	low := PickSetting(transient["cluster.routing.allocation.disk.watermark.low"], persistent["cluster.routing.allocation.disk.watermark.low"], def["cluster.routing.allocation.disk.watermark.low"], defaults.Low)
	high := PickSetting(transient["cluster.routing.allocation.disk.watermark.high"], persistent["cluster.routing.allocation.disk.watermark.high"], def["cluster.routing.allocation.disk.watermark.high"], defaults.High)
	flood := PickSetting(transient["cluster.routing.allocation.disk.watermark.flood_stage"], persistent["cluster.routing.allocation.disk.watermark.flood_stage"], def["cluster.routing.allocation.disk.watermark.flood_stage"], defaults.Flood)

	result := DiskWatermarks{
		Low:          util.StringValue(low),
		High:         util.StringValue(high),
		Flood:        util.StringValue(flood),
		LowPercent:   ParseWatermarkPercent(low),
		HighPercent:  ParseWatermarkPercent(high),
		FloodPercent: ParseWatermarkPercent(flood),
	}
	if result.LowPercent == nil {
		result.LowPercent = defaults.LowPercent
	}
	if result.HighPercent == nil {
		result.HighPercent = defaults.HighPercent
	}
	if result.FloodPercent == nil {
		result.FloodPercent = defaults.FloodPercent
	}
	return result
}

func ParseAllocationEnable(body map[string]any) string {
	if body == nil {
		return "all"
	}
	persistent, transient, def := FlatClusterSettings(body)
	value := PickSetting(
		transient["cluster.routing.allocation.enable"],
		persistent["cluster.routing.allocation.enable"],
		def["cluster.routing.allocation.enable"],
		"all",
	)
	return util.StringValue(value)
}

type IndexBlock struct {
	Index string   `json:"index"`
	Kinds []string `json:"kinds"`
}

var defaultHiddenIndices = regexp.MustCompile(`^\..*`)

func HiddenIndex(name, pattern string) bool {
	if pattern == "" {
		pattern = `^\..*`
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		re = defaultHiddenIndices
	}
	return re.MatchString(name)
}

func ParseIndexBlocks(body map[string]any) []IndexBlock {
	results := []IndexBlock{}
	appendIndex := func(index string, rawBlocks any) {
		if strings.HasPrefix(index, ".") {
			return
		}
		blockMap, ok := rawBlocks.(map[string]any)
		if !ok {
			return
		}
		kinds := map[string]bool{}
		for name, rawBlock := range blockMap {
			enabled := true
			switch block := rawBlock.(type) {
			case bool:
				enabled = block
			case string:
				enabled = !strings.EqualFold(block, "false")
			case map[string]any:
				description := strings.ToLower(util.StringValue(block["description"]))
				if description == "index closed" {
					continue
				}
			}
			if !enabled {
				continue
			}
			canonical := strings.ReplaceAll(strings.ToLower(name), "_", "-")
			switch canonical {
			case "read-only-allow-delete":
				kinds["read_only_allow_delete"] = true
			case "read-only":
				kinds["read_only"] = true
			case "write":
				kinds["write"] = true
			}
		}
		if len(kinds) == 0 {
			return
		}
		kindList := make([]string, 0, len(kinds))
		for kind := range kinds {
			kindList = append(kindList, kind)
		}
		results = append(results, IndexBlock{Index: index, Kinds: kindList})
	}

	if blocks, ok := body["blocks"].(map[string]any); ok {
		if indices, ok := blocks["indices"].(map[string]any); ok {
			for index, rawBlocks := range indices {
				appendIndex(index, rawBlocks)
			}
			return results
		}
	}

	for index, rawIndex := range body {
		indexBody, ok := rawIndex.(map[string]any)
		if !ok {
			continue
		}
		settings := AsMap(indexBody["settings"])
		indexSettings := AsMap(settings["index"])
		blocks, ok := indexSettings["blocks"].(map[string]any)
		if !ok {
			continue
		}
		appendIndex(index, blocks)
	}
	return results
}

type PendingTaskInfo struct {
	Count       int   `json:"count"`
	OldestAgeMs int64 `json:"oldestAgeMs"`
}

func ParsePendingTasks(body []any) PendingTaskInfo {
	info := PendingTaskInfo{Count: len(body), OldestAgeMs: -1}
	for _, item := range body {
		task, ok := item.(map[string]any)
		if !ok {
			continue
		}
		age, ok := util.AnyToInt64(task["time_in_queue_millis"])
		if !ok {
			continue
		}
		if age > info.OldestAgeMs {
			info.OldestAgeMs = age
		}
	}
	return info
}

func AsMap(value any) map[string]any {
	if mapped, ok := value.(map[string]any); ok {
		return mapped
	}
	return map[string]any{}
}

func AsList(value any) []any {
	if list, ok := value.([]any); ok {
		return list
	}
	return []any{}
}

func AsString(value any) string {
	return util.StringValue(value)
}

func AsInt64(value any) (int64, bool) {
	return util.AnyToInt64(value)
}

func AsNumber(value any) *float64 {
	return util.NumberOrNull(value)
}

func StringField(body map[string]any, key string) string {
	return util.StringValue(body[key])
}

func BoolField(body map[string]any, key string) bool {
	switch v := body[key].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	default:
		return false
	}
}

func MapSlice(value any) []map[string]any {
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	rows := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if mapped, ok := item.(map[string]any); ok {
			rows = append(rows, mapped)
		}
	}
	return rows
}
