package cli

import (
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/state"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

func (a *App) searchCommand() *cobra.Command {
	var index string
	var dsl string
	var filters []string
	var timeField, from, to string
	var sorts []string
	var columns []string
	var sourceOnly bool
	var size int
	var all bool
	var limit int
	var batch int
	var scroll string
	var sortField string
	cmd := &cobra.Command{
		Use:   "search [query]",
		Short: "Search documents",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			query := strings.Join(args, " ")
			parsedFilters := []parse.SearchFilter{}
			for _, value := range filters {
				filter, parseErr := parse.ParseFilter(value)
				if parseErr != nil {
					return es.Usagef("%v", parseErr)
				}
				parsedFilters = append(parsedFilters, filter)
			}
			parsedSorts := []parse.SearchSort{}
			for _, value := range sorts {
				parsedSorts = append(parsedSorts, parse.ParseSort(value))
			}
			body := map[string]any{}
			if dsl != "" {
				dslBody, readErr := readJSONBody(dsl)
				if readErr != nil {
					return readErr
				}
				body = dslBody
			} else {
				body = parse.BuildSearchBody(parse.SearchOptions{
					Query:          query,
					Filters:        parsedFilters,
					TimeField:      timeField,
					TimeFrom:       from,
					TimeTo:         to,
					Sort:           parsedSorts,
					Source:         columns,
					Size:           size,
					BoolFilter:     session.Caps.Search.BoolFilter,
					TrackTotalHits: session.Caps.Search.TrackTotalHits,
					UnmappedType:   "",
				})
			}
			if len(columns) > 0 && sourceOnly {
				body["_source"] = columns
			}
			if all {
				if err := a.searchAll(cmd, session, index, body, limit, batch, scroll, columns, sortField); err != nil {
					return err
				}
			} else {
				response, err := session.API.Search(ctx, index, body, nil)
				if err != nil {
					return err
				}
				hits := extractHits(response)
				total := extractTotal(response)
				if err := a.renderHits(response, hits, total, columns); err != nil {
					return err
				}
			}
			name := query
			if name == "" {
				name = "match_all"
			}
			if err := session.Store.AppendSearchHistory(state.SavedSearch{Name: name, Index: index, Body: body, At: time.Now().Format(time.RFC3339)}, 50); err != nil {
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&index, "index", "i", "", "index or pattern to search")
	cmd.Flags().StringVar(&dsl, "dsl", "", "json file with a raw search body, use - for stdin")
	cmd.Flags().StringArrayVar(&filters, "filter", nil, "filter expression, for example status=active or age>=18, prefix with ! to negate")
	cmd.Flags().StringVar(&timeField, "time-field", "", "timestamp field for a range filter")
	cmd.Flags().StringVar(&from, "from", "", "start of the time range")
	cmd.Flags().StringVar(&to, "to", "", "end of the time range")
	cmd.Flags().StringArrayVar(&sorts, "sort", nil, "sort expression, for example @timestamp:desc")
	cmd.Flags().StringSliceVar(&columns, "columns", nil, "source fields to display")
	cmd.Flags().BoolVar(&sourceOnly, "source-only", false, "return only the selected columns")
	cmd.Flags().IntVar(&size, "size", 100, "number of hits per page")
	cmd.Flags().BoolVar(&all, "all", false, "fetch all matching documents")
	cmd.Flags().IntVar(&limit, "limit", 10000, "maximum documents with --all")
	cmd.Flags().IntVar(&batch, "batch", 1000, "page size used with --all")
	cmd.Flags().StringVar(&scroll, "scroll", "1m", "scroll keep alive used with --all")
	cmd.Flags().StringVar(&sortField, "search-after", "", "field used for search_after pagination")

	cmd.AddCommand(a.searchHistogramCommand())
	cmd.AddCommand(a.searchSavedCommand())
	cmd.AddCommand(a.searchHistoryCommand())
	return cmd
}

func readJSONBody(path string) (map[string]any, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = os.ReadFile("/dev/stdin")
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, es.Configf("cannot read %q: %v", path, err)
	}
	var body map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		return nil, es.Usagef("file %q does not contain a json object: %v", path, err)
	}
	return body, nil
}

func extractHits(response map[string]any) []map[string]any {
	hits := parse.AsMap(response["hits"])
	list := parse.AsList(hits["hits"])
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		out = append(out, parse.AsMap(item))
	}
	return out
}

func extractTotal(response map[string]any) int64 {
	hits := parse.AsMap(response["hits"])
	total := hits["total"]
	if mapped, ok := total.(map[string]any); ok {
		value, _ := util.AnyToInt64(mapped["value"])
		return value
	}
	value, _ := util.AnyToInt64(total)
	return value
}

func (a *App) renderHits(response map[string]any, hits []map[string]any, total int64, columns []string) error {
	table := output.Table{}
	for _, column := range columns {
		table.Columns = append(table.Columns, column)
	}
	if len(columns) == 0 {
		table.Columns = []string{"_index", "_id", "_score", "_source"}
	}
	for _, hit := range hits {
		source := parse.AsMap(hit["_source"])
		row := []string{}
		if len(columns) == 0 {
			row = []string{
				util.StringValue(hit["_index"]),
				util.StringValue(hit["_id"]),
				util.StringValue(hit["_score"]),
				compactJSON(source),
			}
		} else {
			for _, column := range columns {
				row = append(row, cellValue(source, column))
			}
		}
		table.Rows = append(table.Rows, row)
	}
	_ = response
	_ = total
	return a.Emit(hits, table)
}

func compactJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return util.Truncate(string(data), 200)
}

func cellValue(source map[string]any, column string) string {
	if value, ok := source[column]; ok {
		switch v := value.(type) {
		case string:
			return v
		case nil:
			return ""
		default:
			return compactJSON(v)
		}
	}
	flat := parse.Flatten(source)
	if value, ok := flat[column]; ok {
		return util.StringValue(value)
	}
	return ""
}

func (a *App) searchAll(cmd *cobra.Command, session *clusterSession, index string, body map[string]any, limit, batch int, scroll string, columns []string, sortField string) error {
	ctx := cmd.Context()
	if batch <= 0 {
		batch = 1000
	}
	if limit <= 0 {
		limit = 10000
	}
	body["size"] = batch
	useSearchAfter := sortField != ""
	if useSearchAfter {
		body["sort"] = []any{map[string]any{sortField: map[string]any{"order": "asc"}}}
	}
	scrollKeepAlive := scroll
	if scrollKeepAlive == "" {
		scrollKeepAlive = "1m"
	}
	collected := []map[string]any{}
	streamed := false
	var scrollID string
	defer func() {
		if scrollID != "" {
			session.API.ClearScroll(ctx, scrollID)
		}
	}()
	pageBody := body
	for {
		var response map[string]any
		var err error
		if scrollID != "" {
			response, err = session.API.Scroll(ctx, scrollID, scroll)
			if err != nil {
				return err
			}
		} else {
			params := url.Values{}
			if !useSearchAfter {
				params.Set("scroll", scrollKeepAlive)
			}
			response, err = session.API.Search(ctx, index, pageBody, params)
			if err != nil {
				return err
			}
		}
		hits := extractHits(response)
		if len(hits) == 0 {
			break
		}
		collected = append(collected, hits...)
		if a.output.Format == output.FormatNDJSON {
			streamed = true
			for _, hit := range hits {
				if err := a.output.Emit(hit, output.Table{}); err != nil {
					return err
				}
			}
		}
		if len(collected) >= limit {
			collected = collected[:limit]
			break
		}
		if useSearchAfter {
			last := hits[len(hits)-1]
			sortValues, ok := last["sort"].([]any)
			if !ok {
				return es.Usagef("search_after pagination requires the sort values in each hit")
			}
			pageBody = cloneBody(body)
			pageBody["search_after"] = sortValues
			continue
		}
		if scrollID == "" {
			scrollID = util.StringValue(response["_scroll_id"])
			if scrollID == "" {
				break
			}
		}
	}
	_ = ctx
	if streamed {
		return nil
	}
	return a.renderHits(nil, collected, int64(len(collected)), columns)
}

func cloneBody(body map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range body {
		out[key] = value
	}
	return out
}

func (a *App) searchHistogramCommand() *cobra.Command {
	var index, field, interval, query, timeField, from, to string
	var filters []string
	cmd := &cobra.Command{
		Use:   "histogram",
		Short: "Aggregate hits into a date histogram",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if field == "" {
				return es.Usagef("--field is required")
			}
			if interval == "" {
				return es.Usagef("--interval is required")
			}
			parsedFilters := []parse.SearchFilter{}
			for _, value := range filters {
				filter, parseErr := parse.ParseFilter(value)
				if parseErr != nil {
					return es.Usagef("%v", parseErr)
				}
				parsedFilters = append(parsedFilters, filter)
			}
			body := parse.BuildHistogramBody(field, interval, query, parsedFilters, timeField, from, to, session.Caps.Search.BoolFilter)
			response, err := session.API.SearchHistogram(cmd.Context(), index, body)
			if err != nil {
				return err
			}
			buckets := parse.AsList(parse.AsMap(parse.AsMap(response["aggregations"])["histogram"])["buckets"])
			table := output.Table{Columns: []string{"key_as_string", "key", "doc_count"}}
			for _, rawBucket := range buckets {
				bucket := parse.AsMap(rawBucket)
				table.Rows = append(table.Rows, []string{
					util.StringValue(bucket["key_as_string"]), util.StringValue(bucket["key"]), util.StringValue(bucket["doc_count"]),
				})
			}
			return a.Emit(buckets, table)
		},
	}
	cmd.Flags().StringVarP(&index, "index", "i", "", "index or pattern")
	cmd.Flags().StringVar(&field, "field", "", "date field")
	cmd.Flags().StringVar(&interval, "interval", "1h", "histogram interval")
	cmd.Flags().StringVar(&query, "query", "", "query string")
	cmd.Flags().StringArrayVar(&filters, "filter", nil, "filter expression")
	cmd.Flags().StringVar(&timeField, "time-field", "", "timestamp field for a range filter")
	cmd.Flags().StringVar(&from, "from", "", "start of the time range")
	cmd.Flags().StringVar(&to, "to", "", "end of the time range")
	return cmd
}

func (a *App) searchSavedCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "saved", Short: "Manage saved searches"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List saved searches",
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			saved, err := store.LoadSavedSearches()
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"name", "index", "at"}}
			for _, entry := range saved {
				table.Rows = append(table.Rows, []string{entry.Name, entry.Index, entry.At})
			}
			return a.Emit(saved, table)
		},
	})
	var index, dsl string
	saveCmd := &cobra.Command{
		Use:   "save <name>",
		Short: "Save a search",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			body, err := readJSONBody(dsl)
			if err != nil {
				return err
			}
			return store.SaveSearch(state.SavedSearch{Name: args[0], Index: index, Body: body})
		},
	}
	saveCmd.Flags().StringVarP(&index, "index", "i", "", "index or pattern")
	saveCmd.Flags().StringVar(&dsl, "dsl", "", "json file with the search body")
	cmd.AddCommand(saveCmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "run <name>",
		Short: "Run a saved search",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			saved, err := store.LoadSavedSearches()
			if err != nil {
				return err
			}
			for _, entry := range saved {
				if entry.Name != args[0] {
					continue
				}
				session, connectErr := a.connect(cmd)
				if connectErr != nil {
					return connectErr
				}
				response, searchErr := session.API.Search(cmd.Context(), entry.Index, entry.Body, nil)
				if searchErr != nil {
					return searchErr
				}
				return a.renderHits(response, extractHits(response), extractTotal(response), nil)
			}
			return es.NotFoundf("saved search " + args[0] + " does not exist")
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a saved search",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			return store.RemoveSearch(args[0])
		},
	})
	return cmd
}

func (a *App) searchHistoryCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "history", Short: "Manage search history"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List search history",
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			entries, err := store.LoadSearchHistory()
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"at", "index", "body"}}
			for _, entry := range entries {
				table.Rows = append(table.Rows, []string{entry.At, entry.Index, compactJSON(entry.Body)})
			}
			return a.Emit(entries, table)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "clear",
		Short: "Clear search history",
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			if err := a.confirm("clear search history"); err != nil {
				return err
			}
			return store.ClearSearchHistory()
		},
	})
	return cmd
}
