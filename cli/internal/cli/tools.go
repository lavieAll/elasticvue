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

func (a *App) toolsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "tools", Short: "Cluster maintenance helpers"}
	cmd.AddCommand(a.toolsAllocationExplainCommand())
	cmd.AddCommand(a.toolsRetryFailedCommand())
	cmd.AddCommand(a.toolsWatermarksCommand())
	cmd.AddCommand(a.toolsIndexBlocksCommand())
	cmd.AddCommand(a.toolsSingleNodeReplicasCommand())
	cmd.AddCommand(a.toolsDrainCommand())
	return cmd
}

func (a *App) toolsAllocationExplainCommand() *cobra.Command {
	var index string
	var shard int
	var primary bool
	cmd := &cobra.Command{
		Use:   "allocation-explain",
		Short: "Explain shard allocation",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Tools.AllocationExplain, "allocation explain", "elasticsearch >= 5"); err != nil {
				return err
			}
			body := map[string]any{}
			if index != "" {
				body["index"] = index
				body["shard"] = shard
				body["primary"] = primary
			}
			response, err := session.API.AllocationExplain(cmd.Context(), body, url.Values{})
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"index", "shard", "primary", "state", "node", "can_remain", "can_rebalance"}}
			currentNode := parse.AsMap(response["current_node"])
			table.Rows = append(table.Rows, []string{
				util.StringValue(response["index"]),
				util.StringValue(response["shard"]),
				util.StringValue(response["primary"]),
				util.StringValue(response["current_state"]),
				util.StringValue(currentNode["name"]),
				util.StringValue(response["can_remain_on_current_node"]),
				util.StringValue(response["can_rebalance_cluster"]),
			})
			return a.Emit(response, table)
		},
	}
	cmd.Flags().StringVar(&index, "index", "", "index name")
	cmd.Flags().IntVar(&shard, "shard", 0, "shard number")
	cmd.Flags().BoolVar(&primary, "primary", false, "explain the primary shard")
	return cmd
}

func (a *App) toolsRetryFailedCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "retry-failed",
		Short: "Retry failed shard allocations",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Tools.RetryFailed, "retry failed allocations", "elasticsearch >= 5"); err != nil {
				return err
			}
			if err := a.confirm("retry failed shard allocations"); err != nil {
				return err
			}
			data, err := session.API.Raw(cmd.Context(), "POST", "_cluster/reroute", url.Values{"retry_failed": []string{"true"}}, []byte("{}"))
			if err != nil {
				return err
			}
			decoded, decodeErr := es.DecodeObject(data)
			if decodeErr != nil {
				return decodeErr
			}
			rows := [][]string{}
			if explanations, ok := decoded["explanations"].([]any); ok {
				for _, item := range explanations {
					explanation := parse.AsMap(item)
					rows = append(rows, []string{
						util.StringValue(explanation["index"]), util.StringValue(explanation["shard"]),
						util.StringValue(explanation["command"]), util.StringValue(explanation["node"]),
					})
				}
			}
			return a.Emit(decoded, output.Table{Columns: []string{"index", "shard", "command", "node"}, Rows: rows})
		},
	}
}

func (a *App) toolsWatermarksCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "watermarks", Short: "Show or change disk watermarks"}
	cmd.AddCommand(&cobra.Command{
		Use:   "show",
		Short: "Show disk watermarks",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.ClusterSettings(cmd.Context(), true, "*.cluster.routing.allocation.disk.watermark")
			if err != nil {
				return err
			}
			watermarks := parse.ParseDiskWatermarks(body)
			return a.Emit(watermarks, output.Table{
				Columns: []string{"level", "value", "percent"},
				Rows: [][]string{
					{"low", watermarks.Low, util.FormatPercent(watermarks.LowPercent)},
					{"high", watermarks.High, util.FormatPercent(watermarks.HighPercent)},
					{"flood", watermarks.Flood, util.FormatPercent(watermarks.FloodPercent)},
				},
			})
		},
	})
	var low, high, flood string
	setCmd := &cobra.Command{
		Use:   "set",
		Short: "Change disk watermarks",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			values := map[string]any{}
			if low != "" {
				values["cluster.routing.allocation.disk.watermark.low"] = low
			}
			if high != "" {
				values["cluster.routing.allocation.disk.watermark.high"] = high
			}
			if flood != "" {
				values["cluster.routing.allocation.disk.watermark.flood_stage"] = flood
			}
			if len(values) == 0 {
				return es.Usagef("provide at least one of --low, --high or --flood")
			}
			if err := a.confirm(fmt.Sprintf("change disk watermarks %v", values)); err != nil {
				return err
			}
			response, err := session.API.PutClusterSettings(cmd.Context(), map[string]any{"persistent": values})
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{
				Columns: []string{"setting", "value"},
				Rows:    [][]string{{"watermarks", compactJSON(values)}},
			})
		},
	}
	setCmd.Flags().StringVar(&low, "low", "", "low watermark, for example 85%")
	setCmd.Flags().StringVar(&high, "high", "", "high watermark, for example 90%")
	setCmd.Flags().StringVar(&flood, "flood", "", "flood stage watermark, for example 95%")
	cmd.AddCommand(setCmd)
	return cmd
}

func (a *App) toolsIndexBlocksCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "index-blocks", Short: "Inspect index blocks"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List indices with write blocks",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			data, err := session.API.Raw(cmd.Context(), "GET", "_all/_settings", url.Values{
				"filter_path":      []string{"*.settings.index.blocks"},
				"expand_wildcards": []string{"all"},
			}, nil)
			if err != nil {
				return err
			}
			decoded, decodeErr := es.DecodeObject(data)
			if decodeErr != nil {
				return decodeErr
			}
			blocks := parse.ParseIndexBlocks(decoded)
			table := output.Table{Columns: []string{"index", "kinds"}}
			for _, block := range blocks {
				table.Rows = append(table.Rows, []string{block.Index, strings.Join(block.Kinds, ",")})
			}
			return a.Emit(blocks, table)
		},
	})
	return cmd
}

func (a *App) toolsSingleNodeReplicasCommand() *cobra.Command {
	var apply bool
	cmd := &cobra.Command{
		Use:   "single-node-replicas",
		Short: "Find indices with replicas on a single node cluster",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			health, err := session.API.ClusterHealth(cmd.Context(), "", "")
			if err != nil {
				return err
			}
			dataNodes, _ := util.AnyToInt64(health["number_of_data_nodes"])
			if dataNodes > 1 {
				return a.Emit(map[string]any{"dataNodes": dataNodes, "indices": []any{}}, output.Table{
					Columns: []string{"data_nodes", "indices"},
					Rows:    [][]string{{fmt.Sprintf("%d", dataNodes), "none, cluster has more than one data node"}},
				})
			}
			indices, err := session.API.CatIndices(cmd.Context(), "", []string{"index", "rep", "health"}, nil)
			if err != nil {
				return err
			}
			affected := []string{}
			for _, index := range indices {
				name := util.StringValue(index["index"])
				if parse.HiddenIndex(name, a.cfg.Defaults.HideIndicesRegex) {
					continue
				}
				replicas, _ := util.AnyToInt64(index["rep"])
				if replicas > 0 {
					affected = append(affected, name)
				}
			}
			if apply && len(affected) > 0 {
				if err := a.confirm(fmt.Sprintf("set number_of_replicas to 0 for %d indices", len(affected))); err != nil {
					return err
				}
				for _, index := range affected {
					if _, err := session.API.PutIndexSettings(cmd.Context(), index, map[string]any{"index": map[string]any{"number_of_replicas": 0}}); err != nil {
						return err
					}
				}
			}
			result := map[string]any{"dataNodes": dataNodes, "indices": affected, "applied": apply}
			table := output.Table{Columns: []string{"data_nodes", "indices", "applied"}}
			table.Rows = append(table.Rows, []string{fmt.Sprintf("%d", dataNodes), strings.Join(affected, ", "), fmt.Sprintf("%v", apply)})
			return a.Emit(result, table)
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "set number_of_replicas to 0 on affected indices")
	return cmd
}

func (a *App) toolsDrainCommand() *cobra.Command {
	var undrain bool
	cmd := &cobra.Command{
		Use:   "drain <node>",
		Short: "Exclude a node from shard allocation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.ClusterSettings(cmd.Context(), false, "")
			if err != nil {
				return err
			}
			existing := util.StringValue(parse.AsMap(parse.AsMap(body["persistent"])["cluster"])["routing"])
			_ = existing
			current := ""
			if persistent, ok := body["persistent"].(map[string]any); ok {
				flat := parse.Flatten(persistent)
				current = util.StringValue(flat["cluster.routing.allocation.exclude._name"])
			}
			names := []string{}
			for _, name := range strings.Split(current, ",") {
				if strings.TrimSpace(name) != "" {
					names = append(names, strings.TrimSpace(name))
				}
			}
			filtered := []string{}
			for _, name := range names {
				if name != args[0] {
					filtered = append(filtered, name)
				}
			}
			if !undrain {
				filtered = append(filtered, args[0])
			}
			if err := a.confirm(fmt.Sprintf("set allocation exclude to %q", strings.Join(filtered, ","))); err != nil {
				return err
			}
			value := strings.Join(filtered, ",")
			response, err := session.API.PutClusterSettings(cmd.Context(), map[string]any{
				"persistent": map[string]any{"cluster.routing.allocation.exclude._name": value},
			})
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{
				Columns: []string{"node", "excluded"},
				Rows:    [][]string{{args[0], value}},
			})
		},
	}
	cmd.Flags().BoolVar(&undrain, "undrain", false, "remove the node from the exclusion list")
	return cmd
}
