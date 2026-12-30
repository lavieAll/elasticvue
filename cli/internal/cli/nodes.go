package cli

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

const (
	nodeStatsMetrics = "jvm,fs,os,process,thread_pool,breaker,indices"
	nodeStatsFilter  = "nodes.*.name,nodes.*.jvm.mem,nodes.*.jvm.uptime_in_millis,nodes.*.fs.total,nodes.*.process,nodes.*.os,nodes.*.indices.docs.count,nodes.*.indices.store.size_in_bytes,nodes.*.thread_pool.*.rejected,nodes.*.breakers.*.tripped"
)

func (a *App) nodesCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "nodes", Short: "Inspect cluster nodes"}
	cmd.AddCommand(a.nodesListCommand())
	cmd.AddCommand(a.nodesWatchCommand())
	cmd.AddCommand(a.nodesGetCommand())
	cmd.AddCommand(a.nodesStatsCommand())
	cmd.AddCommand(a.nodesSettingsCommand())
	cmd.AddCommand(a.nodesAttributesCommand())
	cmd.AddCommand(a.nodesRolesCommand())
	cmd.AddCommand(a.nodesDiskCommand())
	cmd.AddCommand(a.nodesTopCommand())
	return cmd
}

func (a *App) loadNodeRows(cmd *cobra.Command, session *clusterSession, withAttributes bool) ([]parse.NodeRow, parse.DiskWatermarks, error) {
	ctx := cmd.Context()
	catNodes, err := session.API.CatNodes(ctx, catNodeColumns(session.Caps.Nodes.Shards), nil)
	if err != nil {
		return nil, parse.DiskWatermarks{}, err
	}
	details := map[string]parse.NodeStatsDetails{}
	if !session.Caps.Serverless {
		stats, statsErr := session.API.NodesStats(ctx, "", nodeStatsMetrics, nodeStatsFilter)
		if statsErr == nil {
			details = parse.ParseNodeDetails(stats)
		}
	}
	attributes := map[string]map[string]string{}
	if withAttributes {
		attrBody, attrErr := session.API.NodesInfo(ctx, "", "nodes.*.settings.node.attr")
		if attrErr == nil {
			attributes = parse.ParseNodeAttributes(attrBody)
		}
	}
	settingsBody, settingsErr := session.API.ClusterSettings(ctx, true, "*.cluster.routing.allocation.disk.watermark,*.cluster.routing.allocation.enable")
	watermarks := parse.DefaultDiskWatermarks()
	if settingsErr == nil {
		watermarks = parse.ParseDiskWatermarks(settingsBody)
	}
	return parse.BuildNodeRows(catNodes, details, attributes, session.Info.Distribution), watermarks, nil
}

func nodeTable(rows []parse.NodeRow, watermarks parse.DiskWatermarks) output.Table {
	table := output.Table{Columns: []string{"name", "ip", "version", "roles", "master", "cpu", "heap", "heap_used_max", "ram", "disk", "disk_used_total", "shards", "uptime", "docs", "store"}}
	for _, node := range rows {
		master := ""
		if node.Master {
			master = "*"
		}
		table.Rows = append(table.Rows, []string{
			node.Name,
			node.IP,
			node.Version,
			node.Roles,
			master,
			util.FormatPercent(node.CPUPercent),
			util.FormatPercent(node.HeapPercent),
			util.FormatBytesPtr(node.HeapUsedBytes) + " / " + util.FormatBytesPtr(node.HeapMaxBytes),
			util.FormatPercent(node.RAMPercent),
			util.FormatPercent(node.DiskPercent),
			util.FormatBytesPtr(node.DiskUsedBytes) + " / " + util.FormatBytesPtr(node.DiskTotalBytes),
			formatIntPtr(node.Shards),
			formatUptimePtr(node.UptimeMs),
			util.FormatCountPtr(node.Docs),
			util.FormatBytesPtr(node.StoreBytes),
		})
	}
	_ = watermarks
	return table
}

func formatIntPtr(value *int64) string {
	if value == nil {
		return "-"
	}
	return strconv.FormatInt(*value, 10)
}

func formatUptimePtr(value *int64) string {
	if value == nil {
		return "-"
	}
	return util.FormatUptime(*value)
}

func (a *App) nodesListCommand() *cobra.Command {
	var attributes bool
	var watch time.Duration
	var count int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List cluster nodes",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			render := func() error { return a.renderNodeOverview(cmd, session, attributes, "") }
			if watch > 0 {
				return a.watchLoop(cmd, watch, count, render)
			}
			return render()
		},
	}
	cmd.Flags().BoolVar(&attributes, "attributes", false, "include node attributes")
	cmd.Flags().DurationVar(&watch, "watch", 0, "refresh interval, for example 5s")
	cmd.Flags().IntVar(&count, "count", 0, "number of refreshes, 0 means unlimited")
	return cmd
}

func (a *App) nodesWatchCommand() *cobra.Command {
	var interval time.Duration
	var count int
	var attributes bool
	cmd := &cobra.Command{
		Use:   "watch [node]",
		Short: "Watch node metrics",
		Long:  "Refresh node metrics continuously. Pass a node name or ip to watch a single node.",
		Example: `  esctl nodes watch
  esctl nodes watch kve-v11-36 --count 5 --interval 2s
  esctl nodes watch 192.168.23.39 --fields name,cpu,heap,disk`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			filter := ""
			if len(args) == 1 {
				filter = strings.TrimSpace(args[0])
			}
			return a.watchLoop(cmd, interval, count, func() error {
				return a.renderNodeOverview(cmd, session, attributes, filter)
			})
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", 2*time.Second, "refresh interval")
	cmd.Flags().IntVar(&count, "count", 0, "number of refreshes, 0 means unlimited")
	cmd.Flags().BoolVar(&attributes, "attributes", false, "include node attributes")
	return cmd
}

func (a *App) renderNodeOverview(cmd *cobra.Command, session *clusterSession, attributes bool, filter string) error {
	rows, watermarks, err := a.loadNodeRows(cmd, session, attributes)
	if err != nil {
		return err
	}
	if filter != "" {
		filtered := filterNodeRows(rows, filter)
		if len(filtered) == 0 {
			return es.NewError(es.ExitNotFound, "node_not_found", fmt.Sprintf("no node matched %q", filter), "available nodes: "+strings.Join(nodeNames(rows), ", "))
		}
		rows = filtered
	}
	summary := parse.SummarizeNodes(rows, watermarks, session.Info.Distribution)
	return a.Emit(map[string]any{"summary": summary, "nodes": rows}, nodeTable(rows, watermarks))
}

func filterNodeRows(rows []parse.NodeRow, filter string) []parse.NodeRow {
	needle := strings.ToLower(filter)
	filtered := make([]parse.NodeRow, 0, len(rows))
	for _, row := range rows {
		if strings.Contains(strings.ToLower(row.Name), needle) || strings.Contains(strings.ToLower(row.IP), needle) {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

func nodeNames(rows []parse.NodeRow) []string {
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Name)
	}
	sort.Strings(names)
	return names
}

func (a *App) nodesGetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "get <node>",
		Short: "Show a node",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.NodesInfo(cmd.Context(), args[0], "")
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"node", "ip", "version", "roles", "heap_max", "jvm_version"}}
			nodes := parse.AsMap(body["nodes"])
			for id, rawNode := range nodes {
				node := parse.AsMap(rawNode)
				jvm := parse.AsMap(node["jvm"])
				table.Rows = append(table.Rows, []string{
					nonEmpty(util.StringValue(node["name"]), id),
					util.StringValue(node["ip"]),
					util.StringValue(node["version"]),
					util.StringValue(node["roles"]),
					util.StringValue(jvm["mem"]),
					util.StringValue(jvm["version"]),
				})
			}
			return a.Emit(body, table)
		},
	}
}

func (a *App) nodesStatsCommand() *cobra.Command {
	var metrics string
	var full bool
	cmd := &cobra.Command{
		Use:   "stats [node]",
		Short: "Show node statistics",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(!session.Caps.Serverless, "node stats", "a non serverless cluster"); err != nil {
				return err
			}
			node := ""
			if len(args) == 1 {
				node = args[0]
			}
			filter := ""
			if !full {
				filter = nodeStatsFilter
			}
			body, err := session.API.NodesStats(cmd.Context(), node, metrics, filter)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"node", "cpu", "heap", "ram", "disk_used", "disk_total", "load_1m", "docs", "store"}}
			nodes := parse.AsMap(body["nodes"])
			for id, rawNode := range nodes {
				entry := parse.AsMap(rawNode)
				osStats := parse.AsMap(entry["os"])
				cpu := parse.AsMap(osStats["cpu"])
				mem := parse.AsMap(entry["jvm"])
				jvmMem := parse.AsMap(mem["mem"])
				fsStats := parse.AsMap(entry["fs"])
				total := parse.AsMap(fsStats["total"])
				indices := parse.AsMap(entry["indices"])
				docs := parse.AsMap(indices["docs"])
				store := parse.AsMap(indices["store"])
				load := parse.AsMap(osStats["cpu"])
				table.Rows = append(table.Rows, []string{
					nonEmpty(util.StringValue(entry["name"]), id),
					util.StringValue(cpu["percent"]),
					util.StringValue(jvmMem["heap_used_percent"]),
					util.StringValue(osStats["mem"]),
					util.StringValue(total["used_in_bytes"]),
					util.StringValue(total["total_in_bytes"]),
					util.StringValue(load["load_average"]),
					util.StringValue(docs["count"]),
					util.StringValue(store["size_in_bytes"]),
				})
			}
			return a.Emit(body, table)
		},
	}
	cmd.Flags().StringVar(&metrics, "metrics", "jvm,fs,os,process,thread_pool,breaker", "node stats metrics")
	cmd.Flags().BoolVar(&full, "full", false, "return the full response")
	return cmd
}

func redactSettings(value any) any {
	switch node := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, child := range node {
			lower := strings.ToLower(key)
			if strings.Contains(lower, "password") || strings.Contains(lower, "secret") || strings.Contains(lower, "keystore") {
				out[key] = "redacted"
				continue
			}
			out[key] = redactSettings(child)
		}
		return out
	case []any:
		out := make([]any, len(node))
		for index, child := range node {
			out[index] = redactSettings(child)
		}
		return out
	default:
		return value
	}
}

func (a *App) nodesSettingsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "settings",
		Short: "Show static node settings with secrets redacted",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.NodesInfo(cmd.Context(), "", "")
			if err != nil {
				return err
			}
			redacted := redactSettings(body)
			table := output.Table{Columns: []string{"node", "setting_count", "cluster_name"}}
			nodes := parse.AsMap(body["nodes"])
			for id, rawNode := range nodes {
				node := parse.AsMap(rawNode)
				settings := parse.AsMap(node["settings"])
				table.Rows = append(table.Rows, []string{
					nonEmpty(util.StringValue(node["name"]), id),
					strconv.Itoa(len(parse.Flatten(settings))),
					util.StringValue(settings["cluster"]),
				})
			}
			return a.Emit(redacted, table)
		},
	}
}

func (a *App) nodesAttributesCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "attributes",
		Short: "Show node attributes",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.NodesInfo(cmd.Context(), "", "nodes.*.name,nodes.*.settings.node.attr")
			if err != nil {
				return err
			}
			attributes := parse.ParseNodeAttributes(body)
			nodes := parse.AsMap(body["nodes"])
			nameByID := map[string]string{}
			for id, rawNode := range nodes {
				nameByID[id] = nonEmpty(util.StringValue(parse.AsMap(rawNode)["name"]), id)
			}
			table := output.Table{Columns: []string{"node", "attribute", "value"}}
			keys := []string{}
			for id, values := range attributes {
				for key := range values {
					keys = append(keys, id+"\x00"+key)
				}
			}
			sort.Strings(keys)
			for _, composite := range keys {
				parts := strings.SplitN(composite, "\x00", 2)
				table.Rows = append(table.Rows, []string{nameByID[parts[0]], parts[1], attributes[parts[0]][parts[1]]})
			}
			return a.Emit(attributes, table)
		},
	}
}

func (a *App) nodesRolesCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "roles",
		Short: "Show role distribution",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			rows, watermarks, err := a.loadNodeRows(cmd, session, false)
			if err != nil {
				return err
			}
			summary := parse.SummarizeNodes(rows, watermarks, session.Info.Distribution)
			table := output.Table{Columns: []string{"node", "roles", "labels", "master", "data", "coordinating"}}
			for _, node := range rows {
				table.Rows = append(table.Rows, []string{
					node.Name,
					node.Roles,
					strings.Join(parse.RoleLabels(node.Roles, node.Version, session.Info.Distribution), ", "),
					strconv.FormatBool(node.Master),
					strconv.FormatBool(parse.IsDataNode(node.Roles, node.Version, session.Info.Distribution)),
					strconv.FormatBool(parse.IsCoordinatingNode(node.Roles, node.Version, session.Info.Distribution)),
				})
			}
			return a.Emit(summary, table)
		},
	}
}

func (a *App) nodesDiskCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "disk",
		Short: "Show disk usage against watermarks",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			rows, watermarks, err := a.loadNodeRows(cmd, session, false)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"node", "disk", "used", "total", "low", "high", "flood", "state"}}
			for _, node := range rows {
				state := "ok"
				if node.DiskPercent != nil {
					switch {
					case watermarks.FloodPercent != nil && *node.DiskPercent >= *watermarks.FloodPercent:
						state = "flood"
					case watermarks.HighPercent != nil && *node.DiskPercent >= *watermarks.HighPercent:
						state = "high"
					case watermarks.LowPercent != nil && *node.DiskPercent >= *watermarks.LowPercent:
						state = "low"
					}
				}
				table.Rows = append(table.Rows, []string{
					node.Name,
					util.FormatPercent(node.DiskPercent),
					util.FormatBytesPtr(node.DiskUsedBytes),
					util.FormatBytesPtr(node.DiskTotalBytes),
					watermarks.Low, watermarks.High, watermarks.Flood, state,
				})
			}
			return a.Emit(map[string]any{"watermarks": watermarks, "nodes": rows}, table)
		},
	}
}

func (a *App) nodesTopCommand() *cobra.Command {
	var by string
	var limit int
	cmd := &cobra.Command{
		Use:   "top",
		Short: "Show the most loaded nodes",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			rows, watermarks, err := a.loadNodeRows(cmd, session, false)
			if err != nil {
				return err
			}
			metric := func(node parse.NodeRow) *float64 {
				switch by {
				case "heap":
					return node.HeapPercent
				case "disk":
					return node.DiskPercent
				case "shards":
					if node.Shards == nil {
						return nil
					}
					value := float64(*node.Shards)
					return &value
				default:
					return node.CPUPercent
				}
			}
			sort.Slice(rows, func(left, right int) bool {
				leftValue := metric(rows[left])
				rightValue := metric(rows[right])
				if leftValue == nil {
					return false
				}
				if rightValue == nil {
					return true
				}
				return *leftValue > *rightValue
			})
			if limit > 0 && len(rows) > limit {
				rows = rows[:limit]
			}
			return a.Emit(rows, nodeTable(rows, watermarks))
		},
	}
	cmd.Flags().StringVar(&by, "by", "cpu", "sort by: cpu, heap, disk or shards")
	cmd.Flags().IntVar(&limit, "limit", 0, "limit the number of rows")
	return cmd
}

var _ = url.Values{}
var _ = es.ExitOK
