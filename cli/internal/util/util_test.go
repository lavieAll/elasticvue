package util

import (
	"encoding/json"
	"testing"
)

func TestPrettyBytes(t *testing.T) {
	cases := map[int64]string{
		0:                       "0b",
		512:                     "512b",
		1024:                    "1.0kb",
		1536:                    "1.5kb",
		1024 * 1024:             "1.0mb",
		10 * 1024 * 1024 * 1024: "10.0gb",
	}
	for input, expected := range cases {
		if actual := PrettyBytes(input); actual != expected {
			t.Fatalf("PrettyBytes(%d) = %q, expected %q", input, actual, expected)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		left, right string
		expected    int
	}{
		{"7.10.2", "7.10.1", 1},
		{"7.10.2", "7.10.2", 0},
		{"7.2.0", "7.10.0", -1},
		{"1.7.6", "2.0.0", -1},
		{"8.11.0-SNAPSHOT", "8.11.0", 0},
	}
	for _, entry := range cases {
		actual := CompareVersions(entry.left, entry.right)
		if actual != entry.expected {
			t.Fatalf("CompareVersions(%q, %q) = %d, expected %d", entry.left, entry.right, actual, entry.expected)
		}
	}
}

func TestVersionAtLeast(t *testing.T) {
	if !VersionAtLeast("7.10.2", "6.6.0") {
		t.Fatal("7.10.2 should be at least 6.6.0")
	}
	if VersionAtLeast("", "6.6.0") {
		t.Fatal("empty version must not satisfy a requirement")
	}
	if MajorVersion("8.11.0") != 8 {
		t.Fatal("expected major version 8")
	}
}

func TestNumberHelpers(t *testing.T) {
	number := json.Number("123456789012345678")
	value, ok := AnyToInt64(number)
	if !ok || value != 123456789012345678 {
		t.Fatalf("big integer was not preserved: %v %v", value, ok)
	}
	if _, ok := ToNumber("-"); ok {
		t.Fatal("dash must not parse as a number")
	}
	percent := 42.5
	if actual := FormatPercent(&percent); actual != "42.5%" {
		t.Fatalf("unexpected percent %q", actual)
	}
}

func TestFormatDuration(t *testing.T) {
	if FormatDuration(1500) != "1s" {
		t.Fatalf("unexpected duration %q", FormatDuration(1500))
	}
	if FormatDuration(65000) != "1m 5s" {
		t.Fatalf("unexpected duration %q", FormatDuration(65000))
	}
}
