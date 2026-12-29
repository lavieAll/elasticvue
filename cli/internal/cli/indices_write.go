package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

const maxIndicesPerRequest = 16

func (a *App) indicesWriteCommands() []*cobra.Command {
	return []*cobra.Command{
		a.indicesCreateCommand(),
		a.indicesDeleteCommand(),
		a.indicesOpenCloseCommand("close", "Close indices"),
		a.indicesOpenCloseCommand("open", "Open indices"),
		a.indicesMaintenanceCommand("refresh", "Refresh indices", "_refresh"),
		a.indicesMaintenanceCommand("flush", "Flush indices", "_flush"),
		a.indicesMaintenanceCommand("clear-cache", "Clear the request cache", "_cache/clear"),
		a.indicesForcemergeCommand(),
		a.indicesSettingsCommand(),
		a.indicesBlockCommand(),
		a.indicesAliasesWriteCommand(),
		a.indicesReindexCommand(),
		a.indicesCloneCommand(),
	}
}

func chunkIndices(indices []string, size int) [][]string {
	if size <= 0 {
		size = maxIndicesPerRequest
	}
	chunks := [][]string{}
	for start := 0; start < len(indices); start += size {
		end := start + size
		if end > len(indices) {
			end = len(indices)
		}
		chunks = append(chunks, indices[start:end])
	}
	return chunks
}

func (a *App) runOnIndices(indices []string, action func(chunk []string) error) error {
	failures := []string{}
	for _, chunk := range chunkIndices(indices, maxIndicesPerRequest) {
		if err := action(chunk); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", strings.Join(chunk, ","), err))
		}
	}
	if len(failures) > 0 {
		return es.Partialf("some indices failed: " + strings.Join(failures, "; "))
	}
	return nil
}

func (a *App) indicesCreateCommand() *cobra.Command {
	var shards int
	var replicas int
	var mappingFile string
	var settingsFile string
	cmd := &cobra.Command{
		Use:   "create <index>...",
		Short: "Create indices",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body := map[string]any{}
			settings := map[string]any{}
			if shards > 0 {
				settings["number_of_shards"] = shards
			}
			if replicas >= 0 && cmd.Flags().Changed("replicas") {
				settings["number_of_replicas"] = replicas
			}
			if settingsFile != "" {
				fileBody, readErr := readJSONFile(settingsFile)
				if readErr != nil {
					return readErr
				}
				for key, value := range fileBody {
					settings[key] = value
				}
			}
			if len(settings) > 0 {
				body["settings"] = settings
			}
			if mappingFile != "" {
				fileBody, readErr := readJSONFile(mappingFile)
				if readErr != nil {
					return readErr
				}
				body["mappings"] = fileBody
			}
			results := []map[string]any{}
			rows := [][]string{}
			for _, index := range args {
				response, createErr := session.API.CreateIndex(cmd.Context(), index, body)
				if createErr != nil {
					return createErr
				}
				results = append(results, response)
				rows = append(rows, []string{index, "created", util.StringValue(response["acknowledged"])})
			}
			return a.Emit(results, output.Table{Columns: []string{"index", "status", "acknowledged"}, Rows: rows})
		},
	}
	cmd.Flags().IntVar(&shards, "shards", 0, "number of primary shards")
	cmd.Flags().IntVar(&replicas, "replicas", 0, "number of replicas")
	cmd.Flags().StringVar(&mappingFile, "mapping", "", "mapping json file")
	cmd.Flags().StringVar(&settingsFile, "settings", "", "settings json file")
	return cmd
}

func readJSONFile(path string) (map[string]any, error) {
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

func (a *App) indicesDeleteCommand() *cobra.Command {
	var dryRun bool
	var ignoreUnavailable bool
	cmd := &cobra.Command{
		Use:   "delete <index>...",
		Short: "Delete indices",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			for _, index := range args {
				if err := a.guardDestructivePattern(index, session.Caps); err != nil {
					return err
				}
			}
			if err := a.confirm(fmt.Sprintf("delete indices %s", strings.Join(args, ", "))); err != nil {
				return err
			}
			if dryRun {
				return a.Emit(map[string]any{"dryRun": true, "indices": args}, output.Table{
					Columns: []string{"index", "action"}, Rows: [][]string{{strings.Join(args, ", "), "would be deleted"}},
				})
			}
			params := url.Values{}
			if ignoreUnavailable {
				params.Set("ignore_unavailable", "true")
			}
			err = a.runOnIndices(args, func(chunk []string) error {
				response, deleteErr := session.API.DeleteIndex(cmd.Context(), strings.Join(chunk, ","), params)
				if deleteErr != nil {
					return deleteErr
				}
				return a.Emit(response, output.Table{Columns: []string{"index", "status"}, Rows: [][]string{{strings.Join(chunk, ","), "deleted"}}})
			})
			if err == nil {
				session.Store.Audit("indices.delete", map[string]string{"indices": strings.Join(args, ",")}, a.cfg.Defaults.Audit)
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be deleted")
	cmd.Flags().BoolVar(&ignoreUnavailable, "ignore-unavailable", false, "ignore missing indices")
	return cmd
}

func (a *App) indicesOpenCloseCommand(action, short string) *cobra.Command {
	return &cobra.Command{
		Use:   action + " <index>...",
		Short: short,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Indices.OpenClose, action+" indices", "a non serverless cluster"); err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("%s indices %s", action, strings.Join(args, ", "))); err != nil {
				return err
			}
			return a.runOnIndices(args, func(chunk []string) error {
				var response map[string]any
				var actionErr error
				if action == "open" {
					response, actionErr = session.API.OpenIndex(cmd.Context(), strings.Join(chunk, ","))
				} else {
					response, actionErr = session.API.CloseIndex(cmd.Context(), strings.Join(chunk, ","))
				}
				if actionErr != nil {
					return actionErr
				}
				return a.Emit(response, output.Table{
					Columns: []string{"index", "status"},
					Rows:    [][]string{{strings.Join(chunk, ","), action}},
				})
			})
		},
	}
}

func (a *App) indicesMaintenanceCommand(name, short, action string) *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   name + " [index...]",
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if action == "_flush" && !session.Caps.Indices.Flush {
				return es.Unsupportedf("flush is not supported by this cluster", "serverless clusters do not expose the flush api")
			}
			if action == "_cache/clear" && !session.Caps.Indices.ClearCache {
				return es.Unsupportedf("clear cache is not supported by this cluster", "serverless clusters do not expose the cache api")
			}
			indices := args
			if len(indices) == 0 {
				indices = []string{"_all"}
			}
			if dryRun {
				return a.Emit(map[string]any{"dryRun": true, "indices": indices, "action": action}, output.Table{
					Columns: []string{"index", "action"}, Rows: [][]string{{strings.Join(indices, ", "), action}},
				})
			}
			return a.runOnIndices(indices, func(chunk []string) error {
				response, actionErr := session.API.IndexMaintenance(cmd.Context(), strings.Join(chunk, ","), action, nil)
				if actionErr != nil {
					return actionErr
				}
				result := util.StringValue(response["acknowledged"])
				if result == "" {
					shards := parse.AsMap(response["_shards"])
					if len(shards) > 0 {
						result = fmt.Sprintf("%s/%s shards", util.StringValue(shards["successful"]), util.StringValue(shards["total"]))
					}
				}
				return a.Emit(response, output.Table{
					Columns: []string{"index", "action", "result"},
					Rows:    [][]string{{strings.Join(chunk, ","), action, result}},
				})
			})
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be executed")
	return cmd
}

func (a *App) indicesForcemergeCommand() *cobra.Command {
	var maxSegments int
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "forcemerge [index...]",
		Short: "Force merge index segments",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Indices.Forcemerge, "force merge", "elasticsearch >= 2 without serverless"); err != nil {
				return err
			}
			indices := args
			if len(indices) == 0 {
				indices = []string{"_all"}
			}
			params := url.Values{}
			if maxSegments > 0 {
				params.Set("max_num_segments", strconv.Itoa(maxSegments))
			}
			if dryRun {
				return a.Emit(map[string]any{"dryRun": true, "indices": indices}, output.Table{
					Columns: []string{"index", "action"}, Rows: [][]string{{strings.Join(indices, ", "), "forcemerge"}},
				})
			}
			if err := a.confirm(fmt.Sprintf("force merge %s", strings.Join(indices, ", "))); err != nil {
				return err
			}
			return a.runOnIndices(indices, func(chunk []string) error {
				response, actionErr := session.API.IndexMaintenance(cmd.Context(), strings.Join(chunk, ","), "_forcemerge", params)
				if actionErr != nil {
					return actionErr
				}
				return a.Emit(response, output.Table{
					Columns: []string{"index", "action", "shards"},
					Rows:    [][]string{{strings.Join(chunk, ","), "forcemerge", util.StringValue(parseShardCount(response))}},
				})
			})
		},
	}
	cmd.Flags().IntVar(&maxSegments, "max-segments", 1, "maximum number of segments")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be executed")
	return cmd
}

func parseShardCount(response map[string]any) any {
	if shards, ok := response["_shards"].(map[string]any); ok {
		return shards["total"]
	}
	return nil
}

func (a *App) indicesSettingsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "settings", Short: "Show or change index settings"}
	getCmd := &cobra.Command{
		Use:   "get <index>",
		Short: "Show index settings",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.IndexSettings(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"index", "setting", "value"}}
			for index, rawIndex := range body {
				indexBody := map[string]any{}
				if mapped, ok := rawIndex.(map[string]any); ok {
					indexBody = mapped
				}
				settings := map[string]any{}
				if mapped, ok := indexBody["settings"].(map[string]any); ok {
					settings = mapped
				}
				flat := map[string]any{}
				flat = flattenAny(settings, "")
				for key, value := range flat {
					table.Rows = append(table.Rows, []string{index, key, util.StringValue(value)})
				}
			}
			return a.Emit(body, table)
		},
	}
	setCmd := &cobra.Command{
		Use:   "set <index> key=value...",
		Short: "Change index settings",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			values := map[string]any{}
			for _, arg := range args[1:] {
				index := strings.Index(arg, "=")
				if index <= 0 {
					return es.Usagef("setting %q must use key=value", arg)
				}
				key := strings.TrimPrefix(arg[:index], "index.")
				values[key] = parseSettingValue(arg[index+1:])
			}
			if err := a.confirm(fmt.Sprintf("change settings of %s", args[0])); err != nil {
				return err
			}
			body := map[string]any{"index": values}
			response, err := session.API.PutIndexSettings(cmd.Context(), args[0], body)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"index", "acknowledged"}}
			table.Rows = append(table.Rows, []string{args[0], util.StringValue(response["acknowledged"])})
			return a.Emit(response, table)
		},
	}
	cmd.AddCommand(getCmd, setCmd)
	return cmd
}

func flattenAny(value map[string]any, prefix string) map[string]any {
	out := map[string]any{}
	for key, child := range value {
		next := key
		if prefix != "" {
			next = prefix + "." + key
		}
		if mapped, ok := child.(map[string]any); ok {
			for nestedKey, nestedValue := range flattenAny(mapped, next) {
				out[nestedKey] = nestedValue
			}
			continue
		}
		out[next] = child
	}
	return out
}

func (a *App) indicesBlockCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "block", Short: "Set or remove index blocks"}
	var kind string
	setCmd := &cobra.Command{
		Use:   "set <index>...",
		Short: "Set a block on indices",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.setIndexBlock(cmd, args, kind, true)
		},
	}
	setCmd.Flags().StringVar(&kind, "kind", "read_only", "block kind: read_only, read_only_allow_delete or write")
	unblockCmd := &cobra.Command{
		Use:   "unset <index>...",
		Short: "Remove a block from indices",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.setIndexBlock(cmd, args, kind, false)
		},
	}
	unblockCmd.Flags().StringVar(&kind, "kind", "read_only", "block kind: read_only, read_only_allow_delete or write")
	cmd.AddCommand(setCmd, unblockCmd)
	return cmd
}

func (a *App) setIndexBlock(cmd *cobra.Command, indices []string, kind string, enabled bool) error {
	session, err := a.connect(cmd)
	if err != nil {
		return err
	}
	switch kind {
	case "read_only", "read_only_allow_delete", "write":
	default:
		return es.Usagef("unknown block kind %q", kind)
	}
	for _, index := range indices {
		if err := a.guardDestructivePattern(index, session.Caps); err != nil {
			return err
		}
	}
	if err := a.confirm(fmt.Sprintf("set %s=%v on %s", kind, enabled, strings.Join(indices, ", "))); err != nil {
		return err
	}
	body := map[string]any{"index": map[string]any{"blocks": map[string]any{kind: enabled}}}
	return a.runOnIndices(indices, func(chunk []string) error {
		response, blockErr := session.API.PutIndexSettings(cmd.Context(), strings.Join(chunk, ","), body)
		if blockErr != nil {
			return blockErr
		}
		return a.Emit(response, output.Table{
			Columns: []string{"index", "block", "value"},
			Rows:    [][]string{{strings.Join(chunk, ","), kind, strconv.FormatBool(enabled)}},
		})
	})
}

func (a *App) indicesAliasesWriteCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "alias", Short: "Add or remove aliases"}
	var indices []string
	addCmd := &cobra.Command{
		Use:   "add <alias>",
		Short: "Add an alias to indices",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.changeAlias(cmd, "add", args[0], indices)
		},
	}
	addCmd.Flags().StringSliceVar(&indices, "index", nil, "indices to attach the alias to")
	removeCmd := &cobra.Command{
		Use:   "remove <alias>",
		Short: "Remove an alias",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.changeAlias(cmd, "remove", args[0], indices)
		},
	}
	removeCmd.Flags().StringSliceVar(&indices, "index", nil, "indices to detach the alias from")
	cmd.AddCommand(addCmd, removeCmd)
	return cmd
}

func (a *App) changeAlias(cmd *cobra.Command, action, alias string, indices []string) error {
	session, err := a.connect(cmd)
	if err != nil {
		return err
	}
	if len(indices) == 0 {
		return es.Usagef("--index is required")
	}
	actions := []any{}
	for _, index := range indices {
		if action == "add" {
			actions = append(actions, map[string]any{"add": map[string]any{"index": index, "alias": alias}})
		} else {
			actions = append(actions, map[string]any{"remove": map[string]any{"index": index, "alias": alias}})
		}
	}
	if err := a.confirm(fmt.Sprintf("%s alias %s", action, alias)); err != nil {
		return err
	}
	response, err := session.API.UpdateAliases(cmd.Context(), map[string]any{"actions": actions})
	if err != nil {
		return err
	}
	return a.Emit(response, output.Table{
		Columns: []string{"alias", "indices", "action"},
		Rows:    [][]string{{alias, strings.Join(indices, ", "), action}},
	})
}

func (a *App) indicesReindexCommand() *cobra.Command {
	var source string
	var dest string
	var wait bool
	var scriptFile string
	cmd := &cobra.Command{
		Use:   "reindex",
		Short: "Reindex documents into another index",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Indices.Reindex, "reindex", "elasticsearch >= 2"); err != nil {
				return err
			}
			if source == "" || dest == "" {
				return es.Usagef("--source and --dest are required")
			}
			body := map[string]any{"source": map[string]any{"index": source}, "dest": map[string]any{"index": dest}}
			if scriptFile != "" {
				scriptBody, readErr := readJSONFile(scriptFile)
				if readErr != nil {
					return readErr
				}
				body["script"] = scriptBody
			}
			if err := a.confirm(fmt.Sprintf("reindex %s into %s", source, dest)); err != nil {
				return err
			}
			response, err := session.API.Reindex(cmd.Context(), body, wait)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"task", "created", "updated", "failures"}}
			table.Rows = append(table.Rows, []string{
				util.StringValue(response["task"]),
				util.StringValue(response["created"]),
				util.StringValue(response["updated"]),
				util.StringValue(response["failures"]),
			})
			return a.Emit(response, table)
		},
	}
	cmd.Flags().StringVar(&source, "source", "", "source index")
	cmd.Flags().StringVar(&dest, "dest", "", "destination index")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait for completion")
	cmd.Flags().StringVar(&scriptFile, "script", "", "script json file")
	return cmd
}

func (a *App) indicesCloneCommand() *cobra.Command {
	var source string
	var dest string
	cmd := &cobra.Command{
		Use:   "clone",
		Short: "Clone an index",
		Long:  "Clone an index. The source must be read only, use indices block set <source> --kind write before cloning and unset it afterwards.",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Indices.Clone, "clone index", "elasticsearch >= 7 without serverless"); err != nil {
				return err
			}
			if source == "" || dest == "" {
				return es.Usagef("--source and --dest are required")
			}
			if err := a.confirm(fmt.Sprintf("clone %s into %s", source, dest)); err != nil {
				return err
			}
			response, err := session.API.CloneIndex(cmd.Context(), source, dest, map[string]any{})
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{
				Columns: []string{"source", "dest", "acknowledged", "shards_acknowledged"},
				Rows:    [][]string{{source, dest, util.StringValue(response["acknowledged"]), util.StringValue(response["shards_acknowledged"])}},
			})
		},
	}
	cmd.Flags().StringVar(&source, "source", "", "source index")
	cmd.Flags().StringVar(&dest, "dest", "", "destination index")
	return cmd
}
