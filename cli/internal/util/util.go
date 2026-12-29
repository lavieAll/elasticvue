package util

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

func ToNumber(value any) (float64, bool) {
	switch v := value.(type) {
	case nil:
		return 0, false
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func NumberOrNull(value any) *float64 {
	f, ok := ToNumber(value)
	if !ok {
		return nil
	}
	return &f
}

func AnyToInt64(value any) (int64, bool) {
	switch v := value.(type) {
	case nil:
		return 0, false
	case json.Number:
		i, err := v.Int64()
		if err == nil {
			return i, true
		}
		f, ferr := v.Float64()
		if ferr != nil {
			return 0, false
		}
		return int64(f), true
	case float64:
		return int64(v), true
	case int:
		return int64(v), true
	case int64:
		return v, true
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return i, err == nil
	default:
		return 0, false
	}
}

func PrettyBytes(bytes int64) string {
	if bytes < 0 {
		return "-"
	}
	units := []string{"b", "kb", "mb", "gb", "tb", "pb"}
	value := float64(bytes)
	unit := units[0]
	for i, u := range units {
		unit = u
		if value < 1024 || i == len(units)-1 {
			break
		}
		value /= 1024
	}
	if unit == "b" {
		return fmt.Sprintf("%d%s", bytes, unit)
	}
	return fmt.Sprintf("%.1f%s", value, unit)
}

func PrettyCount(value int64) string {
	abs := math.Abs(float64(value))
	switch {
	case abs >= 1e12:
		return fmt.Sprintf("%.1ft", float64(value)/1e12)
	case abs >= 1e9:
		return fmt.Sprintf("%.1fb", float64(value)/1e9)
	case abs >= 1e6:
		return fmt.Sprintf("%.1fm", float64(value)/1e6)
	case abs >= 1e3:
		return fmt.Sprintf("%.1fk", float64(value)/1e3)
	default:
		return strconv.FormatInt(value, 10)
	}
}

func FormatDuration(ms int64) string {
	if ms < 0 {
		return "-"
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	sec := ms / 1000
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	min := sec / 60
	rem := sec % 60
	if rem > 0 {
		return fmt.Sprintf("%dm %ds", min, rem)
	}
	return fmt.Sprintf("%dm", min)
}

func FormatUptime(ms int64) string {
	if ms < 0 {
		return "-"
	}
	minutes := ms / 60000
	hours := minutes / 60
	days := hours / 24
	if days > 0 {
		return fmt.Sprintf("%dd %dh", days, hours%24)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %dm", hours, minutes%60)
	}
	return fmt.Sprintf("%dm", minutes)
}

func FormatFloat(value *float64, digits int) string {
	if value == nil {
		return "-"
	}
	return strconv.FormatFloat(*value, 'f', digits, 64)
}

func FormatPercent(value *float64) string {
	if value == nil {
		return "-"
	}
	return strconv.FormatFloat(*value, 'f', 1, 64) + "%"
}

func FormatCountPtr(value *int64) string {
	if value == nil {
		return "-"
	}
	return PrettyCount(*value)
}

func FormatBytesPtr(value *int64) string {
	if value == nil {
		return "-"
	}
	return PrettyBytes(*value)
}

func CompareVersions(a, b string) int {
	pa := versionParts(a)
	pb := versionParts(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func VersionAtLeast(version, required string) bool {
	if version == "" {
		return false
	}
	return CompareVersions(version, required) >= 0
}

func MajorVersion(version string) int {
	parts := versionParts(version)
	if len(parts) == 0 {
		return 0
	}
	return parts[0]
}

func versionParts(version string) []int {
	cleaned := strings.TrimSpace(version)
	if cleaned == "" {
		return nil
	}
	cleaned = strings.TrimPrefix(cleaned, "v")
	fields := strings.FieldsFunc(cleaned, func(r rune) bool {
		return r == '.' || r == '-' || r == '+'
	})
	parts := make([]int, 0, len(fields))
	for _, field := range fields {
		digits := strings.Builder{}
		for _, r := range field {
			if r >= '0' && r <= '9' {
				digits.WriteRune(r)
				continue
			}
			break
		}
		if digits.Len() == 0 {
			break
		}
		value, err := strconv.Atoi(digits.String())
		if err != nil {
			break
		}
		parts = append(parts, value)
	}
	return parts
}

func Truncate(value string, max int) string {
	if max <= 0 || len(value) <= max {
		return value
	}
	if max <= 1 {
		return value[:max]
	}
	return value[:max-1] + "~"
}

func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func ParseDuration(value string) (time.Duration, error) {
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", value)
	}
	return d, nil
}

func StringValue(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		return fmt.Sprintf("%v", v)
	}
}
