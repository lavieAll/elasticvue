package cli

import (
	"strings"
	"testing"

	"github.com/lavieAll/elasticvue/cli/internal/es"
)

func settingsKeys() []string {
	return []string{
		"cluster.routing.allocation.enable",
		"cluster.routing.allocation.disk.threshold_enabled",
		"cluster.routing.allocation.disk.watermark.high",
		"cluster.routing.allocation.disk.watermark.low",
		"cluster.routing.rebalance.enable",
		"cluster.blocks.read_only",
		"indices.recovery.max_bytes_per_sec",
	}
}

func TestFindSettingKey(t *testing.T) {
	keys := settingsKeys()
	if key, ok := findSettingKey(keys, "cluster.routing.allocation.enable"); !ok || key != "cluster.routing.allocation.enable" {
		t.Fatalf("exact key was not found: %q %v", key, ok)
	}
	if key, ok := findSettingKey(keys, "Cluster.Routing.Allocation.Enable"); !ok || key != "cluster.routing.allocation.enable" {
		t.Fatalf("case insensitive lookup failed: %q %v", key, ok)
	}
	if _, ok := findSettingKey(keys, "cluster.routing.allocation.unknown"); ok {
		t.Fatal("unknown key must not match")
	}
}

func TestFuzzyMatchKey(t *testing.T) {
	key := "cluster.routing.allocation.disk.watermark.high"
	cases := map[string]bool{
		"alloc.enable":   false,
		"watermark.high": true,
		"wtrmk":          true,
		"high":           true,
		"xyz":            false,
		"enable.alloc":   false,
	}
	for pattern, expected := range cases {
		if actual := fuzzyMatchKey(pattern, key); actual != expected {
			t.Fatalf("fuzzyMatchKey(%q) = %v, expected %v", pattern, actual, expected)
		}
	}
}

func TestFilterSettingKeys(t *testing.T) {
	keys := settingsKeys()
	search := filterSettingKeys(keys, "watermark", "")
	if len(search) != 2 {
		t.Fatalf("expected two watermark keys, got %v", search)
	}
	fuzzy := filterSettingKeys(keys, "", "alloc.enable")
	if len(fuzzy) != 2 {
		t.Fatalf("expected two allocation enable keys, got %v", fuzzy)
	}
	all := filterSettingKeys(keys, "", "")
	if len(all) != len(keys) {
		t.Fatalf("empty filter must return all keys, got %d", len(all))
	}
	if len(filterSettingKeys(keys, "does-not-exist", "")) != 0 {
		t.Fatal("unknown search must return no keys")
	}
}

func TestEffectiveSettingValue(t *testing.T) {
	persistent := map[string]any{"a": "persistent", "b": "persistent"}
	transient := map[string]any{"b": "transient"}
	defaults := map[string]any{"c": "default"}
	if value, source := effectiveSettingValue("b", persistent, transient, defaults); value != "transient" || source != "transient" {
		t.Fatalf("transient must win: %v %s", value, source)
	}
	if value, source := effectiveSettingValue("a", persistent, transient, defaults); value != "persistent" || source != "persistent" {
		t.Fatalf("persistent value missing: %v %s", value, source)
	}
	if value, source := effectiveSettingValue("c", persistent, transient, defaults); value != "default" || source != "default" {
		t.Fatalf("default value missing: %v %s", value, source)
	}
	if value, source := effectiveSettingValue("missing", persistent, transient, defaults); value != nil || source != "default" {
		t.Fatalf("missing key must have no value: %v %s", value, source)
	}
}

func TestSettingNotFoundError(t *testing.T) {
	err := settingNotFoundError(settingsKeys(), "alloc.enable", "key")
	if es.ExitCode(err) != es.ExitNotFound {
		t.Fatalf("expected exit code %d, got %d", es.ExitNotFound, es.ExitCode(err))
	}
	if !strings.Contains(es.HintOf(err), "similar keys") {
		t.Fatalf("expected suggestions in hint, got %q", es.HintOf(err))
	}
	searchHint := settingNotFoundError(settingsKeys(), "zzz", "search")
	if !strings.Contains(es.HintOf(searchHint), "--fuzzy") {
		t.Fatalf("expected fuzzy hint for search, got %q", es.HintOf(searchHint))
	}
	fuzzyHint := settingNotFoundError(settingsKeys(), "zzz", "fuzzy")
	if !strings.Contains(es.HintOf(fuzzyHint), "--search") {
		t.Fatalf("expected search hint for fuzzy, got %q", es.HintOf(fuzzyHint))
	}
}

func TestSettingSuggestions(t *testing.T) {
	suggestions := settingSuggestions(settingsKeys(), "watermark", 1)
	if len(suggestions) != 1 {
		t.Fatalf("suggestion limit was not applied: %v", suggestions)
	}
}
