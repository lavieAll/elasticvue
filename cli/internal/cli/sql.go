package cli

import (
	"strconv"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

func (a *App) sqlCommand() *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:   "sql <query>",
		Short: "Run an sql query",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if session.Caps.Search.SQL == nil {
				return a.requireCap(false, "sql", "elasticsearch >= 6.3 or opensearch")
			}
			query := strings.Join(args, " ")
			response, err := session.API.SQL(cmd.Context(), session.Caps.Search.SQL.Path, session.Caps.Search.SQL.Format, query, nil, nil)
			if err != nil {
				return err
			}
			return a.emitSQLResponse(response)
		},
	}
	cmd.Flags().StringVar(&format, "format", "", "sql response format")
	return cmd
}

func (a *App) esqlCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "esql <query>",
		Short: "Run an es|ql query",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if session.Caps.Search.ESQL == nil {
				return a.requireCap(false, "es|ql", "elasticsearch >= 8.11")
			}
			query := strings.Join(args, " ")
			response, err := session.API.SQL(cmd.Context(), session.Caps.Search.ESQL.Path, session.Caps.Search.ESQL.Format, query, nil, nil)
			if err != nil {
				return err
			}
			return a.emitESQLResponse(response)
		},
	}
}

func (a *App) emitSQLResponse(response map[string]any) error {
	columns := parse.AsList(response["columns"])
	rows := parse.AsList(response["rows"])
	names := make([]string, 0, len(columns))
	for _, rawColumn := range columns {
		column := parse.AsMap(rawColumn)
		names = append(names, util.StringValue(column["name"]))
	}
	table := output.Table{Columns: names}
	for _, rawRow := range rows {
		row := parse.AsList(rawRow)
		values := make([]string, 0, len(row))
		for _, value := range row {
			values = append(values, util.StringValue(value))
		}
		table.Rows = append(table.Rows, values)
	}
	result := map[string]any{"columns": names, "rows": rows, "took": response["took"]}
	return a.Emit(result, table)
}

func (a *App) emitESQLResponse(response map[string]any) error {
	columns := parse.AsList(response["columns"])
	names := make([]string, 0, len(columns))
	for _, rawColumn := range columns {
		column := parse.AsMap(rawColumn)
		names = append(names, util.StringValue(column["name"]))
	}
	values := parse.AsList(response["values"])
	table := output.Table{Columns: names}
	for _, rawRow := range values {
		row := parse.AsList(rawRow)
		cells := make([]string, 0, len(row))
		for _, value := range row {
			cells = append(cells, util.StringValue(value))
		}
		table.Rows = append(table.Rows, cells)
	}
	result := map[string]any{"columns": names, "values": values}
	return a.Emit(result, table)
}

var _ = strconv.Itoa
