package cli

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/state"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

var httpMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

func (a *App) restCommand() *cobra.Command {
	var body string
	var bodyFile string
	var params []string
	var curlOnly bool
	cmd := &cobra.Command{
		Use:   "rest [METHOD] <path>",
		Short: "Send raw requests to the cluster",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			method := "GET"
			path := args[0]
			if len(args) == 2 {
				method = strings.ToUpper(args[0])
				path = args[1]
			}
			if !containsString(httpMethods, method) {
				return es.Usagef("invalid method %q, expected one of %s", method, strings.Join(httpMethods, ", "))
			}
			payload := []byte(nil)
			if bodyFile != "" {
				data, err := readBodyFile(bodyFile)
				if err != nil {
					return err
				}
				payload = data
			} else if body != "" {
				payload = []byte(body)
			}
			query := url.Values{}
			for _, param := range params {
				index := strings.Index(param, "=")
				if index <= 0 {
					return es.Usagef("parameter %q must use key=value", param)
				}
				query.Add(param[:index], param[index+1:])
			}
			if curlOnly {
				fmt.Fprintf(a.out, "curl -X %s %s\n", method, buildCurlURL(a.sessionURI(), path, query))
				if len(payload) > 0 {
					fmt.Fprintf(a.out, "  -H 'Content-Type: application/json' -d '%s'\n", strings.ReplaceAll(string(payload), "'", "'\\''"))
				}
				return nil
			}
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			data, err := session.API.Raw(cmd.Context(), method, path, query, payload)
			if err != nil {
				return err
			}
			session.Store.AppendHistory(state.HistoryEntry{Method: method, Path: path, Body: truncateBody(payload)}, 1000)
			decoded, decodeErr := es.DecodeAny(data)
			if decodeErr != nil {
				_, writeErr := fmt.Fprintln(a.out, string(data))
				return writeErr
			}
			return a.Emit(decoded, output.Table{Columns: []string{"key", "value"}, Rows: keyValueRows(decoded)})
		},
	}
	cmd.Flags().StringVar(&body, "body", "", "request body")
	cmd.Flags().StringVar(&bodyFile, "body-file", "", "request body file, use - for stdin")
	cmd.Flags().StringArrayVar(&params, "param", nil, "query parameter key=value")
	cmd.Flags().BoolVar(&curlOnly, "curl", false, "print an equivalent curl command without sending it")
	cmd.AddCommand(a.restSavedCommand())
	cmd.AddCommand(a.restHistoryCommand())
	return cmd
}

func readBodyFile(path string) ([]byte, error) {
	if path == "-" {
		return os.ReadFile("/dev/stdin")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, es.Configf("cannot read %q: %v", path, err)
	}
	return data, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (a *App) sessionURI() string {
	if a.session != nil && a.session.Cluster != nil {
		return a.session.Cluster.URI
	}
	if cluster, err := a.cfg.Cluster(a.clusterName); err == nil {
		return cluster.URI
	}
	return "http://localhost:9200"
}

func buildCurlURL(base, path string, params url.Values) string {
	cleanBase := strings.TrimSuffix(base, "/")
	cleanPath := strings.TrimPrefix(path, "/")
	result := cleanBase + "/" + cleanPath
	if len(params) > 0 {
		result += "?" + params.Encode()
	}
	return result
}

func truncateBody(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	return util.Truncate(string(payload), 2000)
}

func keyValueRows(value any) [][]string {
	rows := [][]string{}
	if mapped, ok := value.(map[string]any); ok {
		for key, child := range mapped {
			rows = append(rows, []string{key, util.Truncate(fmt.Sprintf("%v", child), 200)})
		}
		return rows
	}
	rows = append(rows, []string{"value", util.Truncate(fmt.Sprintf("%v", value), 200)})
	return rows
}

func (a *App) restSavedCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "saved", Short: "Manage saved requests"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List saved requests",
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			saved, err := store.LoadSaved()
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"name", "method", "path", "description"}}
			for _, entry := range saved {
				table.Rows = append(table.Rows, []string{entry.Name, entry.Method, entry.Path, entry.Description})
			}
			return a.Emit(saved, table)
		},
	})
	var method, path, description, body string
	saveCmd := &cobra.Command{
		Use:   "save <name>",
		Short: "Save a request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			if path == "" {
				return es.Usagef("--path is required")
			}
			return store.SaveQuery(state.SavedQuery{
				Name: args[0], Description: description, Method: strings.ToUpper(method), Path: path, Body: body,
			})
		},
	}
	saveCmd.Flags().StringVar(&method, "method", "GET", "http method")
	saveCmd.Flags().StringVar(&path, "path", "", "request path")
	saveCmd.Flags().StringVar(&description, "description", "", "description")
	saveCmd.Flags().StringVar(&body, "body", "", "request body")
	cmd.AddCommand(saveCmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "run <name>",
		Short: "Run a saved request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			saved, err := store.LoadSaved()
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
				var payload []byte
				if entry.Body != "" {
					payload = []byte(entry.Body)
				}
				data, requestErr := session.API.Raw(cmd.Context(), entry.Method, entry.Path, nil, payload)
				if requestErr != nil {
					return requestErr
				}
				store.AppendHistory(state.HistoryEntry{Method: entry.Method, Path: entry.Path, Body: entry.Body}, 1000)
				decoded, decodeErr := es.DecodeAny(data)
				if decodeErr != nil {
					_, writeErr := fmt.Fprintln(a.out, string(data))
					return writeErr
				}
				return a.Emit(decoded, output.Table{Columns: []string{"key", "value"}, Rows: keyValueRows(decoded)})
			}
			return es.NotFoundf("saved request " + args[0] + " does not exist")
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a saved request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			return store.RemoveQuery(args[0])
		},
	})
	return cmd
}

func (a *App) restHistoryCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "history", Short: "Manage request history"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List request history",
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			history, err := store.LoadHistory()
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"at", "method", "path", "body"}}
			for _, entry := range history {
				table.Rows = append(table.Rows, []string{entry.At, entry.Method, entry.Path, util.Truncate(entry.Body, 80)})
			}
			return a.Emit(history, table)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "clear",
		Short: "Clear request history",
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return err
			}
			if err := a.confirm("clear request history"); err != nil {
				return err
			}
			return store.ClearHistory()
		},
	})
	return cmd
}

func (a *App) store() (*state.Store, error) {
	cluster, err := a.cfg.Cluster(a.clusterName)
	if err != nil {
		return nil, err
	}
	return state.New(a.paths.StateDir, cluster.Name), nil
}
