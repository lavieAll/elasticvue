package cli

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/capabilities"
	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

const (
	catNodesColumns  = "ip,id,name,version,heap.percent,heap.current,heap.max,ram.percent,ram.current,ram.max,node.role,master,cpu,disk.used_percent,disk.used,disk.total"
	homeIndexColumns = "index,health,docs.count,store.size,pri,rep"
)

func catNodeColumns(shardsSupported bool) []string {
	columns := strings.Split(catNodesColumns, ",")
	if shardsSupported {
		columns = append(columns, "shards")
	}
	return columns
}

func (a *App) healthCommand() *cobra.Command {
	var waitFor string
	var waitTimeout string
	cmd := &cobra.Command{
		Use:   "health",
		Short: "Show cluster health",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			deadline := time.Now().Add(a.timeout)
			if waitTimeout != "" {
				if parsed, parseErr := time.ParseDuration(waitTimeout); parseErr == nil {
					deadline = time.Now().Add(parsed)
				}
			}
			body, err := session.API.ClusterHealth(ctx, waitFor, waitTimeout)
			if err != nil {
				return err
			}
			for waitFor != "" {
				status := util.StringValue(body["status"])
				if status == waitFor || statusRank(status) >= statusRank(waitFor) || time.Now().After(deadline) {
					break
				}
				select {
				case <-ctx.Done():
					return es.Networkf(ctx.Err(), "health wait cancelled")
				case <-time.After(time.Second):
				}
				body, err = session.API.ClusterHealth(ctx, "", "")
				if err != nil {
					return err
				}
			}
			table := output.Table{Columns: []string{"cluster", "status", "nodes", "data_nodes", "pri", "relocating", "initializing", "unassigned", "pending_tasks", "active_shards_percent"}}
			table.Rows = append(table.Rows, []string{
				util.StringValue(body["cluster_name"]),
				util.StringValue(body["status"]),
				util.StringValue(body["number_of_nodes"]),
				util.StringValue(body["number_of_data_nodes"]),
				util.StringValue(body["active_primary_shards"]),
				util.StringValue(body["relocating_shards"]),
				util.StringValue(body["initializing_shards"]),
				util.StringValue(body["unassigned_shards"]),
				util.StringValue(body["number_of_pending_tasks"]),
				util.StringValue(body["active_shards_percent_as_number"]),
			})
			return a.Emit(body, table)
		},
	}
	cmd.Flags().StringVar(&waitFor, "wait-for", "", "wait until the cluster reaches this status: green, yellow or red")
	cmd.Flags().StringVar(&waitTimeout, "wait-timeout", "60s", "maximum time to wait")
	return cmd
}

func statusRank(status string) int {
	switch status {
	case "green":
		return 3
	case "yellow":
		return 2
	case "red":
		return 1
	}
	return 0
}

func (a *App) dashboardCommand() *cobra.Command {
	var watch time.Duration
	var count int
	cmd := &cobra.Command{
		Use:   "dashboard",
		Short: "Show a single screen overview of the cluster",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if watch > 0 {
				return a.watchLoop(cmd, watch, count, func() error { return a.renderDashboard(cmd, session) })
			}
			return a.renderDashboard(cmd, session)
		},
	}
	cmd.Flags().DurationVar(&watch, "watch", 0, "refresh interval, for example 5s")
	cmd.Flags().IntVar(&count, "count", 0, "number of refreshes, 0 means unlimited")
	return cmd
}

func (a *App) renderDashboard(cmd *cobra.Command, session *clusterSession) error {
	ctx := cmd.Context()
	health, err := session.API.ClusterHealth(ctx, "", "")
	if err != nil {
		return err
	}
	settingsBody, settingsErr := session.API.ClusterSettings(ctx, true, "*.cluster.routing.allocation.disk.watermark,*.cluster.routing.allocation.enable")
	if settingsErr != nil {
		settingsBody = map[string]any{}
	}
	watermarks := parse.ParseDiskWatermarks(settingsBody)
	indices, err := session.API.CatIndices(ctx, "", strings.Split(homeIndexColumns, ","), nil)
	if err != nil {
		return err
	}
	indexRows := []map[string]any{}
	var totalDocs int64
	var totalStore int64
	for _, index := range indices {
		name := util.StringValue(index["index"])
		if parse.HiddenIndex(name, a.cfg.Defaults.HideIndicesRegex) {
			continue
		}
		indexRows = append(indexRows, index)
		docs, _ := util.AnyToInt64(index["docs.count"])
		store, _ := util.AnyToInt64(index["store.size"])
		totalDocs += docs
		totalStore += store
	}
	dashboard := map[string]any{
		"cluster":      util.StringValue(health["cluster_name"]),
		"status":       util.StringValue(health["status"]),
		"nodes":        health["number_of_nodes"],
		"dataNodes":    health["number_of_data_nodes"],
		"indices":      len(indexRows),
		"documents":    totalDocs,
		"storeBytes":   totalStore,
		"unassigned":   health["unassigned_shards"],
		"pendingTasks": health["number_of_pending_tasks"],
		"watermarks":   watermarks,
		"indicesList":  indexRows,
	}
	nodeSummary := map[string]any{}
	if session.Caps.Serverless {
		nodeSummary["available"] = false
	} else {
		catNodes, nodesErr := session.API.CatNodes(ctx, catNodeColumns(session.Caps.Nodes.Shards), nil)
		if nodesErr != nil {
			nodeSummary["available"] = false
			nodeSummary["error"] = nodesErr.Error()
		} else {
			stats, statsErr := session.API.NodesStats(ctx, "", "jvm,fs,os,process,thread_pool,breaker,indices", "nodes.*.name,nodes.*.jvm.mem,nodes.*.fs.total,nodes.*.process,nodes.*.thread_pool.*.rejected,nodes.*.breakers.*.tripped,nodes.*.indices.docs.count,nodes.*.indices.store.size_in_bytes")
			details := map[string]parse.NodeStatsDetails{}
			if statsErr == nil {
				details = parse.ParseNodeDetails(stats)
			}
			rows := parse.BuildNodeRows(catNodes, details, nil, session.Info.Distribution)
			nodeSummary = map[string]any{
				"available": true,
				"summary":   parse.SummarizeNodes(rows, watermarks, session.Info.Distribution),
				"nodes":     rows,
			}
		}
	}
	dashboard["nodeSummary"] = nodeSummary

	tasks := map[string]any{}
	if session.Caps.Tasks {
		taskBody, taskErr := session.API.Tasks(ctx, false, "nodes.*.tasks.*.action,nodes.*.tasks.*.type,nodes.*.tasks.*.running_time_in_nanos,nodes.*.tasks.*.parent_task_id", "")
		if taskErr == nil {
			parsed := parse.ParseTasks(taskBody)
			tasks = map[string]any{"summary": parse.SummarizeTasks(parsed), "tasks": parsed}
		}
	}
	dashboard["tasks"] = tasks

	table := output.Table{Columns: []string{"metric", "value"}}
	table.Rows = append(table.Rows,
		[]string{"cluster", util.StringValue(dashboard["cluster"])},
		[]string{"status", util.StringValue(dashboard["status"])},
		[]string{"nodes", util.StringValue(dashboard["nodes"])},
		[]string{"data nodes", util.StringValue(dashboard["dataNodes"])},
		[]string{"indices", strconv.Itoa(len(indexRows))},
		[]string{"documents", util.PrettyCount(totalDocs)},
		[]string{"store", util.PrettyBytes(totalStore)},
		[]string{"unassigned shards", util.StringValue(dashboard["unassigned"])},
		[]string{"pending tasks", util.StringValue(dashboard["pendingTasks"])},
		[]string{"disk low watermark", watermarks.Low},
		[]string{"disk high watermark", watermarks.High},
		[]string{"disk flood watermark", watermarks.Flood},
	)
	if summary, ok := nodeSummary["summary"].(parse.NodesSummary); ok {
		table.Rows = append(table.Rows,
			[]string{"cpu average", util.FormatPercent(summary.CPUAvg)},
			[]string{"heap average", util.FormatPercent(summary.HeapAvg)},
			[]string{"disk used", util.FormatPercent(summary.Disk.Percent)},
			[]string{"versions", strings.Join(summary.Versions, ", ")},
			[]string{"recently restarted", strings.Join(summary.RecentlyRestarted, ", ")},
		)
	}
	if taskSummary, ok := tasks["summary"].(parse.TasksSummary); ok {
		table.Rows = append(table.Rows,
			[]string{"running tasks", strconv.Itoa(taskSummary.Running)},
			[]string{"long running tasks", strconv.Itoa(taskSummary.LongRunning)},
		)
	}
	return a.Emit(dashboard, table)
}

func (a *App) attentionCommand() *cobra.Command {
	var failOn string
	var skipPending bool
	cmd := &cobra.Command{
		Use:   "attention",
		Short: "Show diagnostic findings for the cluster",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			health, err := session.API.ClusterHealth(ctx, "", "")
			if err != nil {
				return err
			}
			stats, statsErr := session.API.ClusterStats(ctx, "")
			if statsErr != nil {
				stats = nil
			}
			settingsBody, settingsErr := session.API.ClusterSettings(ctx, true, "*.cluster.routing.allocation.disk.watermark,*.cluster.routing.allocation.enable")
			if settingsErr != nil {
				settingsBody = map[string]any{}
			}
			watermarks := parse.ParseDiskWatermarks(settingsBody)
			allocation := parse.ParseAllocationEnable(settingsBody)

			indices, indicesErr := session.API.CatIndices(ctx, "", []string{"index", "health", "docs.count", "store.size", "pri", "rep"}, nil)
			unhealthy := []string{}
			if indicesErr == nil {
				for _, index := range indices {
					status := util.StringValue(index["health"])
					if status == "red" || status == "yellow" {
						unhealthy = append(unhealthy, util.StringValue(index["index"]))
					}
				}
			}

			blocksBody, blocksErr := session.API.Raw(ctx, "GET", "_all/_settings", url.Values{"filter_path": []string{"*.settings.index.blocks"}, "expand_wildcards": []string{"all"}}, nil)
			blocks := []parse.IndexBlock{}
			if blocksErr == nil {
				decoded, decodeErr := es.DecodeObject(blocksBody)
				if decodeErr == nil {
					blocks = parse.ParseIndexBlocks(decoded)
				}
			}

			pending := parse.PendingTaskInfo{}
			if !skipPending {
				pendingTasks, pendingErr := session.API.PendingTasks(ctx)
				if pendingErr == nil {
					pending = parse.ParsePendingTasks(pendingTasks)
				}
			}

			nodes := []parse.NodeRow{}
			monitoringAvailable := !session.Caps.Serverless
			var rejected, breakers int64
			if monitoringAvailable {
				catNodes, nodesErr := session.API.CatNodes(ctx, catNodeColumns(session.Caps.Nodes.Shards), nil)
				if nodesErr != nil {
					monitoringAvailable = false
				} else {
					statsBody, statsErr := session.API.NodesStats(ctx, "", "jvm,fs,os,process,thread_pool,breaker,indices", "nodes.*.name,nodes.*.jvm.mem,nodes.*.jvm.uptime_in_millis,nodes.*.fs.total,nodes.*.process,nodes.*.thread_pool.*.rejected,nodes.*.breakers.*.tripped,nodes.*.indices.docs.count,nodes.*.indices.store.size_in_bytes")
					details := map[string]parse.NodeStatsDetails{}
					if statsErr == nil {
						details = parse.ParseNodeDetails(statsBody)
						rejected = parse.SumRejected(statsBody)
						breakers = parse.SumBreakerTrips(statsBody)
					}
					nodes = parse.BuildNodeRows(catNodes, details, nil, session.Info.Distribution)
				}
			}

			findings := parse.DetectFindings(parse.AttentionInput{
				Health:                   health,
				Stats:                    stats,
				Nodes:                    nodes,
				UnhealthyIndices:         unhealthy,
				Watermarks:               watermarks,
				AllocationEnable:         allocation,
				IndexBlocks:              blocks,
				Pending:                  pending,
				NodesMonitoringAvailable: monitoringAvailable,
				RejectedTotal:            rejected,
				BreakerTotal:             breakers,
			})
			result := map[string]any{
				"cluster":          util.StringValue(health["cluster_name"]),
				"status":           util.StringValue(health["status"]),
				"nodes":            health["number_of_nodes"],
				"dataNodes":        health["number_of_data_nodes"],
				"unassignedShards": health["unassigned_shards"],
				"findings":         findings,
			}
			table := output.Table{Columns: []string{"severity", "id", "title", "summary"}}
			for _, finding := range findings {
				table.Rows = append(table.Rows, []string{finding.Severity, finding.ID, finding.Title, finding.Summary})
			}
			if len(findings) == 0 {
				table.Rows = append(table.Rows, []string{"ok", "-", "no findings", "the cluster looks healthy"})
			}
			if err := a.Emit(result, table); err != nil {
				return err
			}
			if failOn != "" && parse.SeverityAtLeast(parse.MaxSeverity(findings), failOn) {
				return es.NewError(es.ExitUnhealthy, "unhealthy", fmt.Sprintf("cluster has findings at or above %s", failOn), "")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&failOn, "fail-on", "", "exit with code 7 when findings reach this severity: warning or critical")
	cmd.Flags().BoolVar(&skipPending, "skip-pending", false, "skip pending task checks")
	return cmd
}

func (a *App) clusterCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "cluster", Short: "Inspect and manage the cluster"}
	cmd.AddCommand(a.clusterInfoCommand())
	cmd.AddCommand(a.clusterStatsCommand())
	cmd.AddCommand(a.clusterStateCommand())
	cmd.AddCommand(a.clusterPendingCommand())
	cmd.AddCommand(a.clusterSettingsCommand())
	cmd.AddCommand(a.clusterWriteCommands()...)
	return cmd
}

func (a *App) clusterInfoCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "info",
		Short: "Show cluster identity",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.Root(cmd.Context())
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"cluster", "version", "distribution", "node"}}
			table.Rows = append(table.Rows, []string{
				session.Info.ClusterName, session.Info.Version, session.Info.Distribution, util.StringValue(body["name"]),
			})
			return a.Emit(body, table)
		},
	}
}

func (a *App) clusterStatsCommand() *cobra.Command {
	var full bool
	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Show cluster statistics",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			filter := ""
			if !full {
				filter = "cluster_name,status,indices.count,indices.docs.count,indices.store.size_in_bytes,indices.shards.total,nodes.count,nodes.versions,nodes.jvm.mem.heap_used_in_bytes,nodes.jvm.mem.heap_max_in_bytes,nodes.fs.total_in_bytes,nodes.fs.free_in_bytes"
			}
			body, err := session.API.ClusterStats(cmd.Context(), filter)
			if err != nil {
				return err
			}
			indices := parse.AsMap(body["indices"])
			docs := parse.AsMap(indices["docs"])
			store := parse.AsMap(indices["store"])
			shards := parse.AsMap(indices["shards"])
			nodeCounts := parse.AsMap(parse.AsMap(body["nodes"])["count"])
			table := output.Table{Columns: []string{"cluster", "version", "indices", "shards", "documents", "store", "nodes", "data_nodes"}}
			table.Rows = append(table.Rows, []string{
				util.StringValue(body["cluster_name"]),
				util.StringValue(parse.AsMap(body["nodes"])["versions"]),
				util.StringValue(indices["count"]),
				util.StringValue(shards["total"]),
				util.StringValue(docs["count"]),
				util.PrettyBytes(int64OrZero(store["size_in_bytes"])),
				util.StringValue(nodeCounts["total"]),
				util.StringValue(nodeCounts["data"]),
			})
			return a.Emit(body, table)
		},
	}
	cmd.Flags().BoolVar(&full, "full", false, "return the full cluster stats response")
	return cmd
}

func (a *App) clusterStateCommand() *cobra.Command {
	var metrics string
	cmd := &cobra.Command{
		Use:   "state",
		Short: "Show cluster state",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.ClusterState(cmd.Context(), metrics)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"cluster", "version", "master_node", "nodes", "indices"}}
			table.Rows = append(table.Rows, []string{
				util.StringValue(body["cluster_name"]),
				util.StringValue(body["cluster_uuid"]),
				util.StringValue(body["master_node"]),
				strconv.Itoa(len(parse.AsMap(body["nodes"]))),
				strconv.Itoa(len(parse.AsMap(body["metadata"]))),
			})
			return a.Emit(body, table)
		},
	}
	cmd.Flags().StringVar(&metrics, "metrics", "metadata", "state metrics, for example metadata,nodes,routing_table")
	return cmd
}

func (a *App) clusterPendingCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "pending",
		Short: "Show pending cluster tasks",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.PendingTasks(cmd.Context())
			if err != nil {
				return err
			}
			rows := [][]string{}
			for _, item := range body {
				task := parse.AsMap(item)
				rows = append(rows, []string{
					util.StringValue(task["insert_order"]),
					util.StringValue(task["priority"]),
					util.StringValue(task["source"]),
					util.StringValue(task["time_in_queue_millis"]),
					util.StringValue(task["executing"]),
				})
			}
			return a.Emit(body, output.Table{Columns: []string{"order", "priority", "source", "queue_ms", "executing"}, Rows: rows})
		},
	}
}

func (a *App) clusterSettingsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "settings", Short: "Show or change cluster settings"}
	cmd.AddCommand(a.clusterSettingsGetCommand())
	cmd.AddCommand(a.clusterSettingsDiffCommand())
	cmd.AddCommand(a.clusterSettingsSetCommand())
	cmd.AddCommand(a.clusterSettingsResetCommand())
	return cmd
}

func flattenSettings(section map[string]any) map[string]any {
	if section == nil {
		return map[string]any{}
	}
	return parse.Flatten(section)
}

func (a *App) clusterSettingsGetCommand() *cobra.Command {
	var withDefaults bool
	var flat bool
	var search string
	var fuzzy string
	cmd := &cobra.Command{
		Use:   "get [key]",
		Short: "Show cluster settings",
		Long: "Show cluster settings. Pass a key to show one setting, use --search for substring matching or --fuzzy for loose matching.\n" +
			"Searching and single key lookups include default values.",
		Example: `  esctl cluster settings get
  esctl cluster settings get cluster.routing.allocation.enable
  esctl cluster settings get --search watermark
  esctl cluster settings get --fuzzy alloc.enable`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wanted := ""
			if len(args) == 1 {
				wanted = strings.TrimSpace(args[0])
			}
			if wanted != "" && (search != "" || fuzzy != "") {
				return es.Usagef("use either a setting key or --search/--fuzzy, not both")
			}
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			includeDefaults := withDefaults || wanted != "" || search != "" || fuzzy != ""
			body, err := session.API.ClusterSettings(cmd.Context(), includeDefaults, "")
			if err != nil {
				if includeDefaults && es.ExitCode(err) == es.ExitUsage {
					body, err = session.API.ClusterSettings(cmd.Context(), false, "")
					if err != nil {
						return err
					}
					a.info("include_defaults is not supported by this cluster, showing persistent and transient settings only")
				} else {
					return err
				}
			}
			persistent := flattenSettings(parse.AsMap(body["persistent"]))
			transient := flattenSettings(parse.AsMap(body["transient"]))
			defaults := flattenSettings(parse.AsMap(body["defaults"]))
			keys := map[string]bool{}
			for key := range persistent {
				keys[key] = true
			}
			for key := range transient {
				keys[key] = true
			}
			for key := range defaults {
				keys[key] = true
			}
			sorted := make([]string, 0, len(keys))
			for key := range keys {
				sorted = append(sorted, key)
			}
			sort.Strings(sorted)
			if wanted != "" {
				resolved, ok := findSettingKey(sorted, wanted)
				if !ok {
					return settingNotFoundError(sorted, wanted, "key")
				}
				value, source := effectiveSettingValue(resolved, persistent, transient, defaults)
				result := map[string]any{
					"key":        resolved,
					"value":      value,
					"source":     source,
					"persistent": persistent[resolved],
					"transient":  transient[resolved],
					"default":    defaults[resolved],
				}
				table := output.Table{
					Columns: []string{"key", "value", "source", "persistent", "transient", "default"},
					Wide:    true,
					Rows: [][]string{{
						resolved,
						settingValue(value),
						source,
						settingValue(persistent[resolved]),
						settingValue(transient[resolved]),
						settingValue(defaults[resolved]),
					}},
				}
				return a.Emit(result, table)
			}
			filtered := filterSettingKeys(sorted, search, fuzzy)
			if (search != "" || fuzzy != "") && len(filtered) == 0 {
				mode := "search"
				if fuzzy != "" {
					mode = "fuzzy"
				}
				return settingNotFoundError(sorted, search+fuzzy, mode)
			}
			rows := [][]string{}
			settings := map[string]any{}
			for _, key := range filtered {
				source := "default"
				if _, ok := transient[key]; ok {
					source = "transient"
				} else if _, ok := persistent[key]; ok {
					source = "persistent"
				}
				rows = append(rows, []string{
					key,
					settingValue(persistent[key]),
					settingValue(transient[key]),
					settingValue(defaults[key]),
					source,
				})
				settings[key] = map[string]any{
					"persistent": persistent[key],
					"transient":  transient[key],
					"default":    defaults[key],
					"source":     source,
				}
			}
			if flat || search != "" || fuzzy != "" {
				return a.Emit(settings, output.Table{Columns: []string{"key", "persistent", "transient", "default", "source"}, Rows: rows, Wide: true})
			}
			result := map[string]any{
				"persistent": parse.AsMap(body["persistent"]),
				"transient":  parse.AsMap(body["transient"]),
			}
			if includeDefaults {
				result["defaults"] = parse.AsMap(body["defaults"])
			}
			return a.Emit(result, output.Table{Columns: []string{"key", "persistent", "transient", "default", "source"}, Rows: rows, Wide: true})
		},
	}
	cmd.Flags().BoolVar(&withDefaults, "defaults", false, "include default values")
	cmd.Flags().BoolVar(&flat, "flat", false, "flatten nested settings")
	cmd.Flags().StringVarP(&search, "search", "s", "", "only show keys that contain this text")
	cmd.Flags().StringVarP(&fuzzy, "fuzzy", "f", "", "loosely match keys, all characters must appear in order")
	cmd.MarkFlagsMutuallyExclusive("search", "fuzzy")
	return cmd
}

func findSettingKey(keys []string, wanted string) (string, bool) {
	for _, key := range keys {
		if key == wanted {
			return key, true
		}
	}
	for _, key := range keys {
		if strings.EqualFold(key, wanted) {
			return key, true
		}
	}
	return "", false
}

func effectiveSettingValue(key string, persistent, transient, defaults map[string]any) (any, string) {
	if value, ok := transient[key]; ok {
		return value, "transient"
	}
	if value, ok := persistent[key]; ok {
		return value, "persistent"
	}
	if value, ok := defaults[key]; ok {
		return value, "default"
	}
	return nil, "default"
}

func filterSettingKeys(keys []string, search, fuzzy string) []string {
	if search == "" && fuzzy == "" {
		return keys
	}
	filtered := make([]string, 0, len(keys))
	for _, key := range keys {
		if search != "" && strings.Contains(strings.ToLower(key), strings.ToLower(search)) {
			filtered = append(filtered, key)
			continue
		}
		if fuzzy != "" && fuzzyMatchKey(fuzzy, key) {
			filtered = append(filtered, key)
		}
	}
	return filtered
}

func fuzzyMatchKey(pattern, key string) bool {
	needle := []rune(strings.ToLower(pattern))
	position := 0
	for _, char := range strings.ToLower(key) {
		if position < len(needle) && char == needle[position] {
			position++
		}
	}
	return position == len(needle)
}

func settingSuggestions(keys []string, wanted string, limit int) []string {
	suggestions := []string{}
	for _, key := range keys {
		if fuzzyMatchKey(wanted, key) {
			suggestions = append(suggestions, key)
			if len(suggestions) == limit {
				break
			}
		}
	}
	return suggestions
}

func settingNotFoundError(keys []string, wanted, mode string) error {
	if strings.TrimSpace(wanted) == "" {
		return es.NewError(es.ExitNotFound, "setting_not_found", "no cluster settings matched", "use --search or --fuzzy to filter keys")
	}
	message := fmt.Sprintf("no cluster setting matched %q", wanted)
	hint := "use --search for substring matching"
	switch mode {
	case "search":
		hint = "use --fuzzy for looser matching"
	case "fuzzy":
		hint = "use --search for substring matching"
	default:
		if suggestions := settingSuggestions(keys, wanted, 5); len(suggestions) > 0 {
			hint = "similar keys: " + strings.Join(suggestions, ", ")
		}
	}
	return es.NewError(es.ExitNotFound, "setting_not_found", message, hint)
}

func settingValue(value any) string {
	if value == nil {
		return "-"
	}
	return util.StringValue(value)
}

func (a *App) clusterSettingsDiffCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "diff",
		Short: "Compare persistent, transient and default settings",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.ClusterSettings(cmd.Context(), true, "")
			if err != nil {
				return err
			}
			persistent := flattenSettings(parse.AsMap(body["persistent"]))
			transient := flattenSettings(parse.AsMap(body["transient"]))
			defaults := flattenSettings(parse.AsMap(body["defaults"]))
			keys := map[string]bool{}
			for key := range persistent {
				keys[key] = true
			}
			for key := range transient {
				keys[key] = true
			}
			for key := range defaults {
				keys[key] = true
			}
			sorted := make([]string, 0, len(keys))
			for key := range keys {
				sorted = append(sorted, key)
			}
			sort.Strings(sorted)
			rows := [][]string{}
			items := []map[string]any{}
			for _, key := range sorted {
				source := "default"
				effective := defaults[key]
				if value, ok := persistent[key]; ok {
					source = "persistent"
					effective = value
				}
				if value, ok := transient[key]; ok {
					source = "transient"
					effective = value
				}
				rows = append(rows, []string{
					key,
					settingValue(persistent[key]),
					settingValue(transient[key]),
					settingValue(defaults[key]),
					settingValue(effective),
					source,
				})
				items = append(items, map[string]any{
					"key": key, "persistent": persistent[key], "transient": transient[key],
					"default": defaults[key], "effective": effective, "source": source,
				})
			}
			return a.Emit(items, output.Table{Columns: []string{"key", "persistent", "transient", "default", "effective", "source"}, Rows: rows})
		},
	}
}

func int64OrZero(value any) int64 {
	number, _ := util.AnyToInt64(value)
	return number
}

func (a *App) watchLoop(cmd *cobra.Command, interval time.Duration, count int, render func() error) error {
	ctx := cmd.Context()
	iteration := 0
	for {
		if err := render(); err != nil {
			return err
		}
		iteration++
		if count > 0 && iteration >= count {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

func (a *App) requireTasks(caps capabilities.Capabilities) error {
	return a.requireCap(caps.Tasks, "task management", "elasticsearch >= 2.3 without serverless")
}
