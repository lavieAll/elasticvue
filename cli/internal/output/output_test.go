package output

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func render(t *testing.T, options *Options, value any, table Table) string {
	t.Helper()
	buffer := &bytes.Buffer{}
	options.Out = buffer
	if err := options.Emit(value, table); err != nil {
		t.Fatalf("emit failed: %v", err)
	}
	return buffer.String()
}

func TestTableRendering(t *testing.T) {
	table := Table{
		Columns: []string{"name", "value"},
		Rows:    [][]string{{"alpha", "10"}, {"b", "200"}},
	}
	result := render(t, &Options{Format: FormatTable}, nil, table)
	lines := strings.Split(strings.TrimRight(result, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected header, separator and two rows, got %q", result)
	}
	if !strings.HasPrefix(lines[0], "name") {
		t.Fatalf("unexpected header %q", lines[0])
	}
	if !strings.Contains(lines[2], "10") {
		t.Fatalf("unexpected row %q", lines[2])
	}
}

func TestTableTruncatesWideColumns(t *testing.T) {
	table := Table{Columns: []string{"value"}, Rows: [][]string{{strings.Repeat("x", 100)}}}
	result := render(t, &Options{Format: FormatTable}, nil, table)
	if strings.Contains(result, strings.Repeat("x", 100)) {
		t.Fatal("wide columns must be truncated")
	}
}

func TestJSONPreservesBigIntegers(t *testing.T) {
	value := map[string]any{"id": json.Number("9223372036854775807")}
	result := render(t, &Options{Format: FormatJSON}, value, Table{})
	if !strings.Contains(result, "9223372036854775807") {
		t.Fatalf("big integer was lost: %s", result)
	}
	if strings.Contains(result, "\"9223372036854775807\"") {
		t.Fatal("big integer must stay numeric")
	}
}

func TestCSVAndTSV(t *testing.T) {
	table := Table{Columns: []string{"a", "b"}, Rows: [][]string{{"x,y", "z"}}}
	csv := render(t, &Options{Format: FormatCSV}, nil, table)
	if !strings.Contains(csv, "\"x,y\"") {
		t.Fatalf("csv must quote values with commas: %q", csv)
	}
	tsv := render(t, &Options{Format: FormatTSV}, nil, table)
	if !strings.Contains(tsv, "x,y\tz") {
		t.Fatalf("tsv must use tabs: %q", tsv)
	}
}

func TestNDJSON(t *testing.T) {
	value := []any{map[string]any{"a": 1}, map[string]any{"a": 2}}
	result := render(t, &Options{Format: FormatNDJSON}, value, Table{})
	lines := strings.Split(strings.TrimRight(result, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected two ndjson lines, got %q", result)
	}
}

func TestJQFilter(t *testing.T) {
	value := map[string]any{"status": "green", "nodes": 3}
	result := render(t, &Options{Format: FormatJSON, JQ: ".status"}, value, Table{})
	if strings.TrimSpace(result) != `"green"` {
		t.Fatalf("unexpected jq output %q", result)
	}
}

func TestFieldsProjection(t *testing.T) {
	table := Table{Columns: []string{"a", "b"}, Rows: [][]string{{"1", "2"}}}
	result := render(t, &Options{Format: FormatTable, Fields: []string{"b"}}, nil, table)
	if strings.Contains(result, "a  ") || !strings.Contains(result, "b") {
		t.Fatalf("unexpected projection: %q", result)
	}
}

func TestWideTableDoesNotTruncate(t *testing.T) {
	long := strings.Repeat("setting.", 12)
	table := Table{Columns: []string{"key"}, Rows: [][]string{{long}}, Wide: true}
	result := render(t, &Options{Format: FormatTable}, nil, table)
	if !strings.Contains(result, long) {
		t.Fatalf("wide table truncated the key: %q", result)
	}
	narrow := Table{Columns: []string{"key"}, Rows: [][]string{{long}}}
	result = render(t, &Options{Format: FormatTable}, nil, narrow)
	if strings.Contains(result, long) {
		t.Fatal("default table must truncate long values")
	}
}

func TestYAML(t *testing.T) {
	value := map[string]any{"a": json.Number("123")}
	result := render(t, &Options{Format: FormatYAML}, value, Table{})
	if !strings.Contains(result, "a: 123") {
		t.Fatalf("unexpected yaml: %q", result)
	}
}
