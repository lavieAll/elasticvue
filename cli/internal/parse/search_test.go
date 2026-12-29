package parse

import (
	"encoding/json"
	"testing"
)

func TestParseFilterOperators(t *testing.T) {
	cases := []struct {
		input  string
		field  string
		op     string
		value  string
		negate bool
	}{
		{"status=active", "status", "=", "active", false},
		{"status!=active", "status", "=", "active", true},
		{"!status=active", "status", "=", "active", true},
		{"age>=18", "age", ">=", "18", false},
		{"age<65", "age", "<", "65", false},
		{"field:exists", "field", "exists", "", false},
	}
	for _, entry := range cases {
		filter, err := ParseFilter(entry.input)
		if err != nil {
			t.Fatalf("ParseFilter(%q) failed: %v", entry.input, err)
		}
		if filter.Field != entry.field || filter.Op != entry.op || filter.Value != entry.value || filter.Negate != entry.negate {
			t.Fatalf("unexpected filter for %q: %+v", entry.input, filter)
		}
	}
	if _, err := ParseFilter("nooperator"); err == nil {
		t.Fatal("filters without operators must fail")
	}
}

func TestParseSort(t *testing.T) {
	cases := map[string]SearchSort{
		"@timestamp:desc": {"@timestamp", true},
		"@timestamp:asc":  {"@timestamp", false},
		"name":            {"name", false},
		"name desc":       {"name", true},
	}
	for input, expected := range cases {
		if actual := ParseSort(input); actual != expected {
			t.Fatalf("ParseSort(%q) = %+v, expected %+v", input, actual, expected)
		}
	}
}

func TestBuildSearchBody(t *testing.T) {
	body := BuildSearchBody(SearchOptions{
		Query:      "error",
		Filters:    []SearchFilter{{Field: "status", Op: "=", Value: "active"}, {Field: "debug", Op: "exists", Negate: true}},
		TimeField:  "@timestamp",
		TimeFrom:   "now-1h",
		TimeTo:     "now",
		Sort:       []SearchSort{{Field: "@timestamp", Descending: true}},
		Size:       50,
		BoolFilter: true,
	})
	boolQuery := AsMap(AsMap(body["query"])["bool"])
	must := AsList(boolQuery["must"])
	if len(must) != 1 {
		t.Fatalf("unexpected must clauses %+v", must)
	}
	filters := AsList(boolQuery["filter"])
	if len(filters) != 2 {
		t.Fatalf("expected match and range filters, got %+v", filters)
	}
	mustNot := AsList(boolQuery["must_not"])
	if len(mustNot) != 1 {
		t.Fatalf("expected negated filter, got %+v", mustNot)
	}
	if body["size"] != 50 {
		t.Fatalf("unexpected size %+v", body["size"])
	}
	sorts := AsList(body["sort"])
	if len(sorts) != 1 {
		t.Fatalf("unexpected sort %+v", sorts)
	}
}

func TestBuildSearchBodyMatchAll(t *testing.T) {
	body := BuildSearchBody(SearchOptions{Size: 10})
	if _, ok := AsMap(body["query"])["match_all"]; !ok {
		t.Fatalf("expected match_all query, got %+v", body["query"])
	}
}

func TestBuildHistogramBody(t *testing.T) {
	body := BuildHistogramBody("@timestamp", "1h", "", nil, "@timestamp", "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", true)
	aggs := AsMap(body["aggs"])
	histogram := AsMap(AsMap(aggs["histogram"])["date_histogram"])
	if histogram["fixed_interval"] != "1h" {
		t.Fatalf("unexpected histogram %+v", histogram)
	}
	bounds := AsMap(histogram["extended_bounds"])
	if bounds["min"] != "2026-01-01T00:00:00Z" {
		t.Fatalf("unexpected bounds %+v", bounds)
	}
}

func TestFormatSearchHitPreservesNumbers(t *testing.T) {
	hit := map[string]any{
		"_index": "logs",
		"_id":    "1",
		"_score": json.Number("1.5"),
		"_source": map[string]any{
			"id": json.Number("9223372036854775807"),
		},
	}
	formatted := FormatSearchHit(hit)
	source := AsMap(formatted["_source"])
	if _, ok := source["id"].(json.Number); !ok {
		t.Fatalf("big integer was converted: %#v", source["id"])
	}
}
