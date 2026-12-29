package cli

import (
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

const indexListColumns = "health,status,index,pri,rep,docs.count,docs.deleted,store.size,pri.store.size,creation.date.string"

func (a *App) indicesCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "indices", Short: "Inspect and manage indices"}
	cmd.AddCommand(a.indicesListCommand())
	cmd.AddCommand(a.indicesGetCommand())
	cmd.AddCommand(a.indicesMappingsCommand())
	cmd.AddCommand(a.indicesStatsCommand())
	cmd.AddCommand(a.indicesFieldsCommand())
	cmd.AddCommand(a.indicesAliasesCommand())
	cmd.AddCommand(a.indicesWriteCommands()...)
	return cmd
}

func (a *App) indicesListCommand() *cobra.Command {
	var pattern string
	var includeHidden bool
	var all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List indices",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			extra := url.Values{}
			if includeHidden || all {
				extra.Set("expand_wildcards", "all")
			} else if session.Caps.Indices.ExpandWildcardsAll {
				extra.Set("expand_wildcards", "open,closed")
			}
			rows, err := session.API.CatIndices(cmd.Context(), pattern, strings.Split(indexListColumns, ","), extra)
			if err != nil {
				return err
			}
			filtered := make([]map[string]any, 0, len(rows))
			table := output.Table{Columns: []string{"health", "status", "index", "pri", "rep", "docs", "deleted", "store", "pri_store", "created"}}
			for _, row := range rows {
				name := util.StringValue(row["index"])
				if !includeHidden && !all && parse.HiddenIndex(name, a.cfg.Defaults.HideIndicesRegex) {
					continue
				}
				filtered = append(filtered, row)
				table.Rows = append(table.Rows, []string{
					util.StringValue(row["health"]),
					util.StringValue(row["status"]),
					name,
					util.StringValue(row["pri"]),
					util.StringValue(row["rep"]),
					util.StringValue(row["docs.count"]),
					util.StringValue(row["docs.deleted"]),
					util.StringValue(row["store.size"]),
					util.StringValue(row["pri.store.size"]),
					util.StringValue(row["creation.date.string"]),
				})
			}
			sort.Slice(filtered, func(left, right int) bool {
				return util.StringValue(filtered[left]["index"]) < util.StringValue(filtered[right]["index"])
			})
			return a.Emit(filtered, table)
		},
	}
	cmd.Flags().StringVar(&pattern, "pattern", "", "index pattern")
	cmd.Flags().BoolVar(&includeHidden, "hidden", false, "include hidden indices")
	cmd.Flags().BoolVar(&all, "all", false, "include hidden and closed indices")
	return cmd
}

func (a *App) indicesGetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "get <index>",
		Short: "Show index details",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			settings, err := session.API.IndexSettings(ctx, args[0])
			if err != nil {
				return err
			}
			mappings, mappingErr := session.API.IndexMapping(ctx, args[0])
			if mappingErr != nil {
				mappings = map[string]any{}
			}
			stats, statsErr := session.API.IndexStats(ctx, args[0], "")
			if statsErr != nil {
				stats = map[string]any{}
			}
			result := map[string]any{"index": args[0], "settings": settings, "mappings": mappings, "stats": stats}
			settingsFlat := map[string]any{}
			for _, rawIndex := range parse.AsMap(settings) {
				indexBody := parse.AsMap(rawIndex)
				settingsFlat = parse.Flatten(parse.AsMap(indexBody["settings"]))
				break
			}
			table := output.Table{Columns: []string{"key", "value"}}
			keys := make([]string, 0, len(settingsFlat))
			for key := range settingsFlat {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				table.Rows = append(table.Rows, []string{key, util.StringValue(settingsFlat[key])})
			}
			return a.Emit(result, table)
		},
	}
}

func (a *App) indicesMappingsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "mappings", Short: "Show index mappings"}
	var full bool
	getCmd := &cobra.Command{
		Use:   "get <index>",
		Short: "Show the mapping of an index",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.IndexMapping(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"index", "field", "type"}}
			for index, rawIndex := range body {
				indexBody := parse.AsMap(rawIndex)
				mappings := parse.AsMap(indexBody["mappings"])
				properties := parse.AsMap(mappings["properties"])
				if len(properties) == 0 {
					for _, typeBody := range mappings {
						if typeMap, ok := typeBody.(map[string]any); ok {
							if nested, ok := typeMap["properties"].(map[string]any); ok {
								properties = nested
								break
							}
						}
					}
				}
				for field, rawField := range parse.Flatten(properties) {
					table.Rows = append(table.Rows, []string{index, field, util.StringValue(rawField)})
				}
			}
			_ = full
			return a.Emit(body, table)
		},
	}
	getCmd.Flags().BoolVar(&full, "full", false, "return the full mapping response")
	cmd.AddCommand(getCmd)
	return cmd
}

func (a *App) indicesStatsCommand() *cobra.Command {
	var metrics string
	cmd := &cobra.Command{
		Use:   "stats <index>",
		Short: "Show index statistics",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Indices.Stats, "index stats", "a non serverless cluster"); err != nil {
				return err
			}
			body, err := session.API.IndexStats(cmd.Context(), args[0], metrics)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"index", "docs", "deleted", "store", "pri_store", "segments"}}
			for index, rawIndex := range parse.AsMap(body["indices"]) {
				indexBody := parse.AsMap(rawIndex)
				total := parse.AsMap(indexBody["total"])
				docs := parse.AsMap(total["docs"])
				store := parse.AsMap(total["store"])
				primaries := parse.AsMap(indexBody["primaries"])
				priStore := parse.AsMap(primaries["store"])
				segments := parse.AsMap(total["segments"])
				table.Rows = append(table.Rows, []string{
					index,
					util.StringValue(docs["count"]),
					util.StringValue(docs["deleted"]),
					util.PrettyBytes(int64OrZero(store["size_in_bytes"])),
					util.PrettyBytes(int64OrZero(priStore["size_in_bytes"])),
					util.StringValue(segments["count"]),
				})
			}
			return a.Emit(body, table)
		},
	}
	cmd.Flags().StringVar(&metrics, "metrics", "", "stats metrics, for example docs,store,segments")
	return cmd
}

func (a *App) indicesFieldsCommand() *cobra.Command {
	var fields []string
	cmd := &cobra.Command{
		Use:   "fields <index>",
		Short: "Show field capabilities",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Search.FieldCaps, "field capabilities", "elasticsearch >= 5.0"); err != nil {
				return err
			}
			body, err := session.API.FieldCaps(cmd.Context(), args[0], fields)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"field", "type", "searchable", "aggregatable", "indices"}}
			for field, rawField := range parse.AsMap(body["fields"]) {
				fieldBody := parse.AsMap(rawField)
				types := []string{}
				searchable := false
				aggregatable := false
				indices := []string{}
				for typeName, rawType := range fieldBody {
					types = append(types, typeName)
					typeBody := parse.AsMap(rawType)
					if parse.BoolField(typeBody, "searchable") {
						searchable = true
					}
					if parse.BoolField(typeBody, "aggregatable") {
						aggregatable = true
					}
					indices = append(indices, util.StringValue(typeBody["indices"]))
				}
				table.Rows = append(table.Rows, []string{
					field, strings.Join(types, ","), strconv.FormatBool(searchable), strconv.FormatBool(aggregatable), strings.Join(indices, ","),
				})
			}
			return a.Emit(body, table)
		},
	}
	cmd.Flags().StringSliceVar(&fields, "field", nil, "limit to specific fields")
	return cmd
}

func (a *App) indicesAliasesCommand() *cobra.Command {
	var indexFilter string
	cmd := &cobra.Command{Use: "aliases", Short: "Manage index aliases"}
	list := &cobra.Command{
		Use:   "list",
		Short: "List aliases",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.CatAliases(cmd.Context(), "")
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"alias", "index", "write_index", "routing"}}
			rows := []map[string]any{}
			for _, entry := range body {
				if indexFilter != "" && util.StringValue(entry["index"]) != indexFilter {
					continue
				}
				rows = append(rows, entry)
				table.Rows = append(table.Rows, []string{
					util.StringValue(entry["alias"]),
					util.StringValue(entry["index"]),
					util.StringValue(entry["is_write_index"]),
					util.StringValue(entry["routing.index"]),
				})
			}
			return a.Emit(rows, table)
		},
	}
	list.Flags().StringVar(&indexFilter, "index", "", "only show aliases of this index")
	cmd.AddCommand(list)
	return cmd
}
