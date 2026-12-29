package parse

import (
	"encoding/json"
	"testing"
)

func TestFlatten(t *testing.T) {
	input := map[string]any{
		"a": map[string]any{"b": 1, "c": map[string]any{"d": "x"}},
		"e": true,
	}
	flat := Flatten(input)
	if flat["a.b"] != 1 || flat["a.c.d"] != "x" || flat["e"] != true {
		t.Fatalf("unexpected flatten result %+v", flat)
	}
}

func TestParseDiskWatermarks(t *testing.T) {
	body := map[string]any{
		"persistent": map[string]any{
			"cluster": map[string]any{"routing": map[string]any{"allocation": map[string]any{"disk": map[string]any{
				"watermark": map[string]any{"high": "91%"},
			}}}},
		},
		"transient": map[string]any{
			"cluster": map[string]any{"routing": map[string]any{"allocation": map[string]any{"disk": map[string]any{
				"watermark": map[string]any{"flood_stage": "97%"},
			}}}},
		},
	}
	watermarks := ParseDiskWatermarks(body)
	if watermarks.High != "91%" || watermarks.Flood != "97%" || watermarks.Low != "85%" {
		t.Fatalf("unexpected watermarks %+v", watermarks)
	}
	if watermarks.HighPercent == nil || *watermarks.HighPercent != 91 {
		t.Fatalf("high percent not parsed: %+v", watermarks.HighPercent)
	}
}

func TestParseDiskWatermarksBytes(t *testing.T) {
	body := map[string]any{
		"persistent": map[string]any{
			"cluster.routing.allocation.disk.watermark.low": "500mb",
		},
	}
	watermarks := ParseDiskWatermarks(body)
	if watermarks.Low != "500mb" {
		t.Fatalf("unexpected low watermark %q", watermarks.Low)
	}
	if watermarks.LowPercent == nil || *watermarks.LowPercent != 85 {
		t.Fatal("byte based watermarks must fall back to the default percent")
	}
}

func TestParseAllocationEnable(t *testing.T) {
	body := map[string]any{
		"transient": map[string]any{"cluster.routing.allocation.enable": "none"},
	}
	if allocation := ParseAllocationEnable(body); allocation != "none" {
		t.Fatalf("unexpected allocation %q", allocation)
	}
	if allocation := ParseAllocationEnable(nil); allocation != "all" {
		t.Fatalf("default allocation must be all, got %q", allocation)
	}
}

func TestParseIndexBlocks(t *testing.T) {
	body := map[string]any{
		"logs": map[string]any{
			"settings": map[string]any{
				"index": map[string]any{
					"blocks": map[string]any{
						"read_only_allow_delete": map[string]any{
							"description": "index.blocks.read_only_allow_delete",
						},
						"write": map[string]any{
							"description": "index.blocks.write",
							"levels":      []any{"write"},
						},
					},
				},
			},
		},
		"closed": map[string]any{
			"settings": map[string]any{
				"index": map[string]any{
					"blocks": map[string]any{
						"read_only": map[string]any{"description": "index closed", "levels": []any{"read"}},
					},
				},
			},
		},
	}
	blocks := ParseIndexBlocks(body)
	if len(blocks) != 1 || blocks[0].Index != "logs" {
		t.Fatalf("unexpected blocks %+v", blocks)
	}
	if len(blocks[0].Kinds) != 2 {
		t.Fatalf("expected two block kinds, got %+v", blocks[0].Kinds)
	}
}

func TestParsePendingTasks(t *testing.T) {
	info := ParsePendingTasks([]any{
		map[string]any{"time_in_queue_millis": json.Number("1200")},
		map[string]any{"time_in_queue_millis": json.Number("3500")},
	})
	if info.Count != 2 || info.OldestAgeMs != 3500 {
		t.Fatalf("unexpected pending tasks %+v", info)
	}
}

func TestHiddenIndex(t *testing.T) {
	if !HiddenIndex(".tasks", `^\..*`) {
		t.Fatal(".tasks must be hidden by default")
	}
	if HiddenIndex("logs-2026", `^\..*`) {
		t.Fatal("regular indices must not be hidden")
	}
	if HiddenIndex("logs-2026", `(`) {
		t.Fatal("invalid patterns must fall back to the default")
	}
}
