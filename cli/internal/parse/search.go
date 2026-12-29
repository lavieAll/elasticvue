package parse

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/util"
)

type SearchFilter struct {
	Field  string
	Op     string
	Value  string
	Value2 string
	Negate bool
}

type SearchSort struct {
	Field      string
	Descending bool
}

type SearchOptions struct {
	Query          string
	Filters        []SearchFilter
	TimeField      string
	TimeFrom       string
	TimeTo         string
	Sort           []SearchSort
	Source         []string
	Size           int
	From           int
	ExactTotal     bool
	BoolFilter     bool
	TrackTotalHits bool
	UnmappedType   string
}

func ParseFilter(value string) (SearchFilter, error) {
	negate := false
	trimmed := strings.TrimSpace(value)
	if strings.HasPrefix(trimmed, "!") && !strings.HasPrefix(trimmed, "!=") {
		negate = true
		trimmed = strings.TrimSpace(trimmed[1:])
	}
	operators := []string{"!=", ">=", "<=", "=", ">", "<"}
	for _, op := range operators {
		index := strings.Index(trimmed, op)
		if index <= 0 {
			continue
		}
		field := strings.TrimSpace(trimmed[:index])
		value := strings.TrimSpace(trimmed[index+len(op):])
		if field == "" {
			return SearchFilter{}, fmt.Errorf("filter %q has an empty field", value)
		}
		if op == "!=" {
			negate = true
			op = "="
		}
		return SearchFilter{Field: field, Op: op, Value: strings.Trim(value, `"'`), Negate: negate}, nil
	}
	if strings.HasSuffix(trimmed, ":exists") {
		field := strings.TrimSuffix(trimmed, ":exists")
		return SearchFilter{Field: field, Op: "exists", Negate: negate}, nil
	}
	return SearchFilter{}, fmt.Errorf("filter %q must use one of =, !=, >, >=, <, <= or field:exists", value)
}

func ParseSort(value string) SearchSort {
	field := strings.TrimSpace(value)
	descending := false
	lower := strings.ToLower(field)
	switch {
	case strings.HasSuffix(lower, ":desc"):
		descending = true
		field = strings.TrimSpace(field[:len(field)-5])
	case strings.HasSuffix(lower, ":asc"):
		field = strings.TrimSpace(field[:len(field)-4])
	case strings.HasSuffix(lower, " desc"):
		descending = true
		field = strings.TrimSpace(field[:len(field)-5])
	case strings.HasSuffix(lower, " asc"):
		field = strings.TrimSpace(field[:len(field)-4])
	}
	return SearchSort{Field: field, Descending: descending}
}

func filterClause(filter SearchFilter, boolFilter bool) map[string]any {
	switch filter.Op {
	case "exists":
		if boolFilter {
			return map[string]any{"exists": map[string]any{"field": filter.Field}}
		}
		return map[string]any{"constant_score": map[string]any{"filter": map[string]any{"exists": map[string]any{"field": filter.Field}}}}
	case ">", ">=", "<", "<=":
		key := map[string]string{">": "gt", ">=": "gte", "<": "lt", "<=": "lte"}[filter.Op]
		value := filter.Value
		if number, err := strconv.ParseFloat(value, 64); err == nil {
			return map[string]any{"range": map[string]any{filter.Field: map[string]any{key: number}}}
		}
		return map[string]any{"range": map[string]any{filter.Field: map[string]any{key: value}}}
	default:
		return map[string]any{"match_phrase": map[string]any{filter.Field: filter.Value}}
	}
}

func BuildSearchBody(opts SearchOptions) map[string]any {
	must := []any{}
	filter := []any{}
	mustNot := []any{}

	query := strings.TrimSpace(opts.Query)
	if query != "" && query != "*" {
		must = append(must, map[string]any{"query_string": map[string]any{"query": query}})
	}
	for _, entry := range opts.Filters {
		clause := filterClause(entry, opts.BoolFilter)
		if entry.Negate {
			mustNot = append(mustNot, clause)
			continue
		}
		filter = append(filter, clause)
	}
	if opts.TimeField != "" {
		rangeBody := map[string]any{}
		if opts.TimeFrom != "" {
			rangeBody["gte"] = opts.TimeFrom
		}
		if opts.TimeTo != "" {
			rangeBody["lte"] = opts.TimeTo
		}
		if opts.BoolFilter {
			rangeBody["format"] = "strict_date_optional_time||epoch_millis"
		}
		filter = append(filter, map[string]any{"range": map[string]any{opts.TimeField: rangeBody}})
	}

	hasClauses := len(must)+len(filter)+len(mustNot) > 0
	body := map[string]any{
		"from": opts.From,
		"size": opts.Size,
	}
	if hasClauses {
		boolQuery := map[string]any{}
		if len(must) > 0 {
			boolQuery["must"] = must
		}
		if len(filter) > 0 {
			boolQuery["filter"] = filter
		}
		if len(mustNot) > 0 {
			boolQuery["must_not"] = mustNot
		}
		body["query"] = map[string]any{"bool": boolQuery}
	} else {
		body["query"] = map[string]any{"match_all": map[string]any{}}
	}

	sorts := []any{}
	for _, sort := range opts.Sort {
		order := "asc"
		if sort.Descending {
			order = "desc"
		}
		entry := map[string]any{"order": order}
		if opts.UnmappedType != "" && !strings.HasPrefix(sort.Field, "_") {
			entry["unmapped_type"] = opts.UnmappedType
		}
		sorts = append(sorts, map[string]any{sort.Field: entry})
	}
	body["sort"] = sorts
	if len(opts.Source) > 0 {
		body["_source"] = opts.Source
	}
	if opts.ExactTotal && opts.TrackTotalHits {
		body["track_total_hits"] = true
	}
	return body
}

func BuildHistogramBody(field, interval, query string, filters []SearchFilter, timeField, from, to string, boolFilter bool) map[string]any {
	base := BuildSearchBody(SearchOptions{
		Query:      query,
		Filters:    filters,
		TimeField:  timeField,
		TimeFrom:   from,
		TimeTo:     to,
		Size:       0,
		BoolFilter: boolFilter,
	})
	base["size"] = 0
	histogram := map[string]any{
		"field":          field,
		"fixed_interval": interval,
		"min_doc_count":  0,
	}
	if from != "" && to != "" {
		histogram["extended_bounds"] = map[string]any{"min": from, "max": to}
	}
	base["aggs"] = map[string]any{
		"histogram": map[string]any{"date_histogram": histogram},
	}
	return base
}

func FormatSearchHit(hit map[string]any) map[string]any {
	source, _ := hit["_source"].(map[string]any)
	out := map[string]any{
		"_index": util.StringValue(hit["_index"]),
		"_id":    util.StringValue(hit["_id"]),
	}
	if hit["_score"] != nil {
		out["_score"] = hit["_score"]
	}
	if source != nil {
		out["_source"] = source
	}
	return out
}
