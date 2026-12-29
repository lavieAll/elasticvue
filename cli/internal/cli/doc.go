package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

func (a *App) docCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "doc", Short: "Read and write documents"}
	cmd.AddCommand(a.docGetCommand())
	cmd.AddCommand(a.docPutCommand("put"))
	cmd.AddCommand(a.docPutCommand("index"))
	cmd.AddCommand(a.docUpdateCommand())
	cmd.AddCommand(a.docDeleteCommand())
	cmd.AddCommand(a.docBulkCommand())
	cmd.AddCommand(a.docDeleteByQueryCommand())
	return cmd
}

func (a *App) docGetCommand() *cobra.Command {
	var routing string
	cmd := &cobra.Command{
		Use:   "get <index> <id>",
		Short: "Read a document",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.DocGet(cmd.Context(), args[0], args[1], routing)
			if err != nil {
				return err
			}
			source := parse.AsMap(body["_source"])
			table := output.Table{Columns: []string{"field", "value"}}
			flat := parse.Flatten(source)
			keys := make([]string, 0, len(flat))
			for key := range flat {
				keys = append(keys, key)
			}
			for _, key := range keys {
				table.Rows = append(table.Rows, []string{key, util.StringValue(flat[key])})
			}
			return a.Emit(body, table)
		},
	}
	cmd.Flags().StringVar(&routing, "routing", "", "routing value")
	return cmd
}

func (a *App) docPutCommand(action string) *cobra.Command {
	var file string
	var refresh string
	cmd := &cobra.Command{
		Use:   action + " <index> [id] --file <json>",
		Short: "Write a document",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := readJSONBody(file)
			if err != nil {
				return err
			}
			index := args[0]
			id := ""
			if len(args) == 2 {
				id = args[1]
			}
			var response map[string]any
			if id == "" {
				response, err = session.API.DocIndex(cmd.Context(), index, body, refresh)
			} else {
				response, err = session.API.DocPut(cmd.Context(), index, id, body, refresh)
			}
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"index", "id", "result", "version"}}
			table.Rows = append(table.Rows, []string{
				util.StringValue(response["_index"]), util.StringValue(response["_id"]),
				util.StringValue(response["result"]), util.StringValue(response["_version"]),
			})
			return a.Emit(response, table)
		},
	}
	cmd.Flags().StringVar(&file, "file", "-", "json file containing the document, use - for stdin")
	cmd.Flags().StringVar(&refresh, "refresh", "", "refresh policy: true, false or wait_for")
	return cmd
}

func (a *App) docUpdateCommand() *cobra.Command {
	var file string
	var refresh string
	cmd := &cobra.Command{
		Use:   "update <index> <id> --file <json>",
		Short: "Update a document",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := readJSONBody(file)
			if err != nil {
				return err
			}
			var payload map[string]any
			if _, hasDoc := body["doc"]; hasDoc {
				payload = body
			} else {
				payload = map[string]any{"doc": body}
			}
			response, err := session.API.DocUpdate(cmd.Context(), args[0], args[1], payload, refresh)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"index", "id", "result", "version"}}
			table.Rows = append(table.Rows, []string{
				util.StringValue(response["_index"]), util.StringValue(response["_id"]),
				util.StringValue(response["result"]), util.StringValue(response["_version"]),
			})
			return a.Emit(response, table)
		},
	}
	cmd.Flags().StringVar(&file, "file", "-", "json file containing the fields to update, use - for stdin")
	cmd.Flags().StringVar(&refresh, "refresh", "", "refresh policy")
	return cmd
}

func (a *App) docDeleteCommand() *cobra.Command {
	var refresh string
	cmd := &cobra.Command{
		Use:   "delete <index> <id>",
		Short: "Delete a document",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("delete document %s/%s", args[0], args[1])); err != nil {
				return err
			}
			response, err := session.API.DocDelete(cmd.Context(), args[0], args[1], refresh)
			if err != nil {
				return err
			}
			session.Store.Audit("doc.delete", map[string]string{"index": args[0], "id": args[1]}, a.cfg.Defaults.Audit)
			table := output.Table{Columns: []string{"index", "id", "result"}}
			table.Rows = append(table.Rows, []string{args[0], args[1], util.StringValue(response["result"])})
			return a.Emit(response, table)
		},
	}
	cmd.Flags().StringVar(&refresh, "refresh", "", "refresh policy")
	return cmd
}

func (a *App) docBulkCommand() *cobra.Command {
	var file string
	var batch int
	var refresh string
	cmd := &cobra.Command{
		Use:   "bulk --file <ndjson>",
		Short: "Bulk index documents from an ndjson file",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			lines, err := readBulkLines(file)
			if err != nil {
				return err
			}
			if batch <= 0 {
				batch = 1000
			}
			total := 0
			errors := 0
			failed := []map[string]any{}
			for start := 0; start < len(lines); start += batch {
				end := start + batch
				if end > len(lines) {
					end = len(lines)
				}
				payload := []byte(strings.Join(lines[start:end], "\n") + "\n")
				response, bulkErr := session.API.Bulk(cmd.Context(), payload, refresh)
				if bulkErr != nil {
					return bulkErr
				}
				total += int(int64Value(response["items"]))
				if parse.BoolField(response, "errors") {
					for _, rawItem := range parse.AsList(response["items"]) {
						item := parse.AsMap(rawItem)
						for action, rawResult := range item {
							result := parse.AsMap(rawResult)
							if status, ok := util.AnyToInt64(result["status"]); ok && status >= 300 {
								errors++
								failed = append(failed, map[string]any{"action": action, "result": result})
							}
						}
					}
				}
			}
			result := map[string]any{"total": total, "errors": errors, "failures": failed}
			table := output.Table{Columns: []string{"total", "errors"}}
			table.Rows = append(table.Rows, []string{fmt.Sprintf("%d", total), fmt.Sprintf("%d", errors)})
			if emitErr := a.Emit(result, table); emitErr != nil {
				return emitErr
			}
			if errors > 0 {
				for _, failure := range failed {
					result := parse.AsMap(failure["result"])
					errorBody := parse.AsMap(result["error"])
					fmt.Fprintf(a.errOut, "failed %s id=%s status=%s reason=%s\n",
						util.StringValue(failure["action"]), util.StringValue(result["_id"]),
						util.StringValue(result["status"]), util.StringValue(errorBody["reason"]))
				}
				return es.Partialf(fmt.Sprintf("%d of %d bulk items failed", errors, total))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&file, "file", "-", "ndjson file, use - for stdin")
	cmd.Flags().IntVar(&batch, "batch", 1000, "actions per bulk request")
	cmd.Flags().StringVar(&refresh, "refresh", "", "refresh policy")
	return cmd
}

func int64Value(value any) int64 {
	number, _ := util.AnyToInt64(value)
	if list, ok := value.([]any); ok && number == 0 {
		return int64(len(list))
	}
	return number
}

func readBulkLines(path string) ([]string, error) {
	var file *os.File
	var err error
	if path == "-" || path == "" {
		file = os.Stdin
	} else {
		file, err = os.Open(path)
		if err != nil {
			return nil, es.Configf("cannot read %q: %v", path, err)
		}
		defer file.Close()
	}
	lines := []string{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 1024*1024), 32*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if !json.Valid([]byte(line)) {
			return nil, es.Usagef("bulk input contains an invalid json line: %s", util.Truncate(line, 120))
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, es.Configf("cannot read bulk input: %v", err)
	}
	return lines, nil
}

func (a *App) docDeleteByQueryCommand() *cobra.Command {
	var query string
	var queryFile string
	var dryRun bool
	var refresh string
	cmd := &cobra.Command{
		Use:   "delete-by-query <index>",
		Short: "Delete documents matching a query",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Indices.DeleteByQuery, "delete by query", "elasticsearch >= 5"); err != nil {
				return err
			}
			var body map[string]any
			if queryFile != "" {
				body, err = readJSONBody(queryFile)
				if err != nil {
					return err
				}
			} else if query != "" {
				var decoded map[string]any
				if jsonErr := json.Unmarshal([]byte(query), &decoded); jsonErr != nil {
					return es.Usagef("--query is not valid json: %v", jsonErr)
				}
				body = decoded
			} else {
				return es.Usagef("provide --query or --query-file")
			}
			payload := body
			if _, hasQuery := body["query"]; !hasQuery {
				payload = map[string]any{"query": body}
			}
			if dryRun {
				return a.Emit(map[string]any{"dryRun": true, "index": args[0], "body": payload}, output.Table{
					Columns: []string{"index", "action"}, Rows: [][]string{{args[0], "would delete matching documents"}},
				})
			}
			if err := a.confirm(fmt.Sprintf("delete documents from %s by query", args[0])); err != nil {
				return err
			}
			response, err := session.API.DeleteByQuery(cmd.Context(), args[0], payload, refresh)
			if err != nil {
				return err
			}
			session.Store.Audit("doc.delete_by_query", map[string]string{"index": args[0]}, a.cfg.Defaults.Audit)
			table := output.Table{Columns: []string{"deleted", "version_conflicts", "failures", "took_ms"}}
			table.Rows = append(table.Rows, []string{
				util.StringValue(response["deleted"]), util.StringValue(response["version_conflicts"]),
				util.StringValue(response["failures"]), util.StringValue(response["took"]),
			})
			return a.Emit(response, table)
		},
	}
	cmd.Flags().StringVar(&query, "query", "", "query json, for example {\"match_all\":{}}")
	cmd.Flags().StringVar(&queryFile, "query-file", "", "file containing the query json")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be deleted")
	cmd.Flags().StringVar(&refresh, "refresh", "", "refresh policy")
	return cmd
}
