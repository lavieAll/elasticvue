package cli

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

func templatePath(kind, name string) string {
	base := "_index_template"
	switch kind {
	case "legacy":
		base = "_template"
	case "component":
		base = "_component_template"
	}
	if name == "" {
		return base
	}
	return base + "/" + url.PathEscape(name)
}

func templateEntries(kind string, body map[string]any) []map[string]any {
	entries := []map[string]any{}
	switch kind {
	case "index":
		for _, rawItem := range parse.AsList(body["index_templates"]) {
			item := parse.AsMap(rawItem)
			template := parse.AsMap(item["index_template"])
			entries = append(entries, map[string]any{
				"name":           util.StringValue(item["name"]),
				"index_patterns": template["index_patterns"],
				"order":          template["priority"],
				"version":        template["version"],
				"composed_of":    template["composed_of"],
			})
		}
	case "component":
		for _, rawItem := range parse.AsList(body["component_templates"]) {
			item := parse.AsMap(rawItem)
			template := parse.AsMap(item["component_template"])
			entries = append(entries, map[string]any{
				"name":           util.StringValue(item["name"]),
				"index_patterns": template["index_patterns"],
				"order":          template["version"],
				"version":        template["version"],
				"composed_of":    template["composed_of"],
			})
		}
	default:
		for name, rawTemplate := range body {
			template := parse.AsMap(rawTemplate)
			entries = append(entries, map[string]any{
				"name":           name,
				"index_patterns": template["index_patterns"],
				"order":          template["order"],
				"version":        template["version"],
				"composed_of":    template["composed_of"],
			})
		}
	}
	return entries
}

func patternsText(value any) string {
	patterns := parse.AsList(value)
	parts := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		parts = append(parts, util.StringValue(pattern))
	}
	return strings.Join(parts, ",")
}

func (a *App) templatesCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "templates", Short: "Inspect index templates"}
	cmd.AddCommand(a.templatesListCommand())
	cmd.AddCommand(a.templatesGetCommand())
	cmd.AddCommand(a.templatesDeleteCommand())
	return cmd
}

func (a *App) templatesListCommand() *cobra.Command {
	var kind string
	var legacy bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List templates",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if legacy {
				kind = "legacy"
			}
			if kind == "" {
				kind = "index"
			}
			if (kind == "index" || kind == "component") && !session.Caps.Indices.ComposableTemplates {
				if kind == "index" {
					kind = "legacy"
				} else {
					return a.requireCap(false, "component templates", "elasticsearch >= 7.8")
				}
			}
			data, err := session.API.Raw(cmd.Context(), "GET", templatePath(kind, ""), nil, nil)
			if err != nil {
				return err
			}
			decoded, decodeErr := es.DecodeObject(data)
			if decodeErr != nil {
				return decodeErr
			}
			table := output.Table{Columns: []string{"name", "index_patterns", "order", "version", "composed_of"}}
			items := templateEntries(kind, decoded)
			for _, item := range items {
				item["type"] = kind
				table.Rows = append(table.Rows, []string{
					util.StringValue(item["name"]),
					patternsText(item["index_patterns"]),
					util.StringValue(item["order"]),
					util.StringValue(item["version"]),
					patternsText(item["composed_of"]),
				})
			}
			return a.Emit(items, table)
		},
	}
	cmd.Flags().StringVar(&kind, "type", "index", "template type: legacy, index or component")
	cmd.Flags().BoolVar(&legacy, "legacy", false, "shortcut for --type legacy")
	return cmd
}

func (a *App) templatesGetCommand() *cobra.Command {
	var kind string
	cmd := &cobra.Command{
		Use:   "get <name>",
		Short: "Show a template",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			data, err := session.API.Raw(cmd.Context(), "GET", templatePath(kind, args[0]), nil, nil)
			if err != nil {
				return err
			}
			decoded, decodeErr := es.DecodeObject(data)
			if decodeErr != nil {
				return decodeErr
			}
			table := output.Table{Columns: []string{"name", "index_patterns", "order", "version"}}
			for _, item := range templateEntries(kind, decoded) {
				table.Rows = append(table.Rows, []string{
					util.StringValue(item["name"]),
					patternsText(item["index_patterns"]),
					util.StringValue(item["order"]),
					util.StringValue(item["version"]),
				})
			}
			return a.Emit(decoded, table)
		},
	}
	cmd.Flags().StringVar(&kind, "type", "index", "template type: legacy, index or component")
	return cmd
}

func (a *App) templatesDeleteCommand() *cobra.Command {
	var kind string
	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a template",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("delete %s template %s", kind, args[0])); err != nil {
				return err
			}
			response, err := session.API.DeleteIndexTemplate(cmd.Context(), kind, args[0])
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{Columns: []string{"template", "type", "acknowledged"}, Rows: [][]string{{args[0], kind, util.StringValue(response["acknowledged"])}}})
		},
	}
	cmd.Flags().StringVar(&kind, "type", "index", "template type: legacy, index or component")
	return cmd
}

func (a *App) dataStreamsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "data-streams", Short: "Inspect data streams"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List data streams",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Tools.DataStreams, "data streams", "elasticsearch >= 7.9"); err != nil {
				return err
			}
			body, err := session.API.DataStreams(cmd.Context())
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"name", "status", "indices", "template"}}
			streams := []map[string]any{}
			for _, rawStream := range parse.AsList(body["data_streams"]) {
				stream := parse.AsMap(rawStream)
				indices := []string{}
				for _, rawIndex := range parse.AsList(stream["indices"]) {
					indices = append(indices, util.StringValue(parse.AsMap(rawIndex)["index_name"]))
				}
				streams = append(streams, map[string]any{
					"name":     util.StringValue(stream["name"]),
					"status":   util.StringValue(stream["status"]),
					"indices":  indices,
					"template": util.StringValue(stream["template"]),
				})
				table.Rows = append(table.Rows, []string{
					util.StringValue(stream["name"]), util.StringValue(stream["status"]), strings.Join(indices, ","), util.StringValue(stream["template"]),
				})
			}
			return a.Emit(streams, table)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "get <name>",
		Short: "Show a data stream",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Tools.DataStreams, "data streams", "elasticsearch >= 7.9"); err != nil {
				return err
			}
			body, err := session.API.DataStream(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"name", "status", "template"}}
			for _, rawStream := range parse.AsList(body["data_streams"]) {
				stream := parse.AsMap(rawStream)
				table.Rows = append(table.Rows, []string{util.StringValue(stream["name"]), util.StringValue(stream["status"]), util.StringValue(stream["template"])})
			}
			return a.Emit(body, table)
		},
	})
	return cmd
}
