package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

func (a *App) shardsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "shards", Short: "Inspect shards"}
	cmd.AddCommand(a.shardsListCommand())
	cmd.AddCommand(a.shardsProblemsCommand())
	cmd.AddCommand(a.shardsRecoveryCommand())
	return cmd
}

func (a *App) loadShards(cmd *cobra.Command, session *clusterSession, index string) ([]parse.Shard, []string, error) {
	ctx := cmd.Context()
	rows, err := session.API.CatShards(ctx, index)
	if err != nil {
		return nil, nil, err
	}
	shards := parse.ParseShards(rows)
	dataNodes := []string{}
	if nodeRows, _, nodeErr := a.loadNodeRows(cmd, session, false); nodeErr == nil {
		for _, node := range nodeRows {
			if parse.IsDataNode(node.Roles, node.Version, session.Info.Distribution) {
				dataNodes = append(dataNodes, node.Name)
			}
		}
	}
	return shards, dataNodes, nil
}

func shardTable(shards []parse.Shard) output.Table {
	table := output.Table{Columns: []string{"index", "shard", "prirep", "state", "node", "docs", "store", "reason", "severity"}}
	for _, shard := range shards {
		severity := parse.ShardSeverity(shard)
		if severity == "" {
			severity = "-"
		}
		table.Rows = append(table.Rows, []string{
			shard.Index, shard.Shard, shard.Prirep, shard.State, shard.Node, shard.Docs, shard.Store, shard.Reason, severity,
		})
	}
	return table
}

func (a *App) shardsListCommand() *cobra.Command {
	var index string
	var node string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List shards",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			shards, dataNodes, err := a.loadShards(cmd, session, index)
			if err != nil {
				return err
			}
			if node != "" {
				filtered := make([]parse.Shard, 0, len(shards))
				for _, shard := range shards {
					if parse.ShardNodeName(shard) == node {
						filtered = append(filtered, shard)
					}
				}
				shards = filtered
			}
			summary := parse.SummarizeShards(shards, dataNodes)
			return a.Emit(map[string]any{"summary": summary, "shards": shards}, shardTable(shards))
		},
	}
	cmd.Flags().StringVar(&index, "index", "", "limit to one index")
	cmd.Flags().StringVar(&node, "node", "", "limit to one node")
	return cmd
}

func (a *App) shardsProblemsCommand() *cobra.Command {
	var index string
	cmd := &cobra.Command{
		Use:   "problems",
		Short: "Show unassigned and moving shards",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			shards, dataNodes, err := a.loadShards(cmd, session, index)
			if err != nil {
				return err
			}
			problems := parse.ProblemShards(shards)
			summary := parse.SummarizeShards(shards, dataNodes)
			return a.Emit(map[string]any{"summary": summary, "shards": problems}, shardTable(problems))
		},
	}
	cmd.Flags().StringVar(&index, "index", "", "limit to one index")
	return cmd
}

func (a *App) shardsRecoveryCommand() *cobra.Command {
	var index string
	var watch time.Duration
	var count int
	cmd := &cobra.Command{
		Use:   "recovery",
		Short: "Show shard recovery progress",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			render := func() error {
				body, err := session.API.Recovery(cmd.Context(), index)
				if err != nil {
					return err
				}
				table := output.Table{Columns: []string{"index", "shard", "type", "stage", "source", "target", "files_percent", "bytes_percent"}}
				for name, rawIndex := range parse.AsMap(body) {
					indexBody := parse.AsMap(rawIndex)
					for _, rawShard := range parse.AsList(indexBody["shards"]) {
						shard := parse.AsMap(rawShard)
						table.Rows = append(table.Rows, []string{
							name,
							util.StringValue(shard["id"]),
							util.StringValue(shard["type"]),
							util.StringValue(shard["stage"]),
							util.StringValue(parse.AsMap(shard["source"])["name"]),
							util.StringValue(parse.AsMap(shard["target"])["name"]),
							util.StringValue(parse.AsMap(shard["index"])["files_percent"]),
							util.StringValue(parse.AsMap(shard["index"])["bytes_percent"]),
						})
					}
				}
				return a.Emit(body, table)
			}
			if watch > 0 {
				return a.watchLoop(cmd, watch, count, render)
			}
			return render()
		},
	}
	cmd.Flags().StringVar(&index, "index", "", "limit to one index")
	cmd.Flags().DurationVar(&watch, "watch", 0, "refresh interval")
	cmd.Flags().IntVar(&count, "count", 0, "number of refreshes")
	return cmd
}

func (a *App) tasksCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "tasks", Short: "Inspect and manage tasks"}
	cmd.AddCommand(a.tasksListCommand())
	cmd.AddCommand(a.tasksGetCommand())
	cmd.AddCommand(a.tasksWatchCommand())
	cmd.AddCommand(a.tasksCancelCommand())
	return cmd
}

const tasksFilterPath = "nodes.*.name,nodes.*.tasks.*.action,nodes.*.tasks.*.type,nodes.*.tasks.*.description,nodes.*.tasks.*.start_time_in_millis,nodes.*.tasks.*.running_time_in_nanos,nodes.*.tasks.*.cancellable,nodes.*.tasks.*.cancelled,nodes.*.tasks.*.parent_task_id,nodes.*.tasks.*.status.total,nodes.*.tasks.*.status.created,nodes.*.tasks.*.status.updated,nodes.*.tasks.*.status.deleted,nodes.*.tasks.*.status.noops,nodes.*.tasks.*.status.version_conflicts"

func (a *App) tasksListCommand() *cobra.Command {
	var category string
	var taskType string
	var longRunning bool
	var all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List running tasks",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireTasks(session.Caps); err != nil {
				return err
			}
			body, err := session.API.Tasks(cmd.Context(), true, tasksFilterPath, "")
			if err != nil {
				return err
			}
			tasks := parse.ParseTasks(body)
			if !all {
				tasks = parse.VisibleTasks(tasks, []string{"persistent"}, []string{"monitor"})
			}
			if category != "" {
				filtered := []parse.Task{}
				for _, task := range tasks {
					if task.Category == category {
						filtered = append(filtered, task)
					}
				}
				tasks = filtered
			}
			if taskType != "" {
				filtered := []parse.Task{}
				for _, task := range tasks {
					if task.Type == taskType {
						filtered = append(filtered, task)
					}
				}
				tasks = filtered
			}
			if longRunning {
				filtered := []parse.Task{}
				for _, task := range tasks {
					if task.RunningMs != nil && *task.RunningMs >= parse.LongRunningMs {
						filtered = append(filtered, task)
					}
				}
				tasks = filtered
			}
			summary := parse.SummarizeTasks(tasks)
			table := taskTable(tasks)
			return a.Emit(map[string]any{"summary": summary, "tasks": tasks}, table)
		},
	}
	cmd.Flags().StringVar(&category, "category", "", "filter by category, for example reindex")
	cmd.Flags().StringVar(&taskType, "type", "", "filter by task type")
	cmd.Flags().BoolVar(&longRunning, "long-running", false, "only tasks running for at least 60 seconds")
	cmd.Flags().BoolVar(&all, "all", false, "include monitor and persistent tasks")
	return cmd
}

func taskTable(tasks []parse.Task) output.Table {
	table := output.Table{Columns: []string{"id", "node", "category", "type", "action", "running", "progress", "cancellable", "description"}}
	for _, task := range tasks {
		running := "-"
		if task.RunningMs != nil {
			running = util.FormatDuration(*task.RunningMs)
		}
		progress := "-"
		if task.Progress != nil {
			progress = strconv.FormatFloat(*task.Progress, 'f', 1, 64) + "%"
		}
		table.Rows = append(table.Rows, []string{
			task.ID, task.Node, task.Category, task.Type, task.Action, running, progress,
			strconv.FormatBool(task.Cancellable), util.Truncate(task.Description, 80),
		})
	}
	return table
}

func (a *App) tasksGetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "get <task_id>",
		Short: "Show a task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireTasks(session.Caps); err != nil {
				return err
			}
			body, err := session.API.Task(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"id", "action", "running", "cancellable", "description"}}
			task := parse.AsMap(body["task"])
			table.Rows = append(table.Rows, []string{
				util.StringValue(task["id"]),
				util.StringValue(task["action"]),
				util.StringValue(task["running_time_in_nanos"]),
				util.StringValue(task["cancellable"]),
				util.StringValue(task["description"]),
			})
			return a.Emit(body, table)
		},
	}
}

func (a *App) tasksWatchCommand() *cobra.Command {
	var interval time.Duration
	var count int
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Watch running tasks",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireTasks(session.Caps); err != nil {
				return err
			}
			render := func() error {
				body, err := session.API.Tasks(cmd.Context(), true, tasksFilterPath, "")
				if err != nil {
					return err
				}
				tasks := parse.VisibleTasks(parse.ParseTasks(body), []string{"persistent"}, []string{"monitor"})
				return a.Emit(map[string]any{"summary": parse.SummarizeTasks(tasks), "tasks": tasks}, taskTable(tasks))
			}
			return a.watchLoop(cmd, interval, count, render)
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", 2*time.Second, "refresh interval")
	cmd.Flags().IntVar(&count, "count", 0, "number of refreshes")
	return cmd
}

func (a *App) tasksCancelCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "cancel <task_id>...",
		Short: "Cancel tasks",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireTasks(session.Caps); err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("cancel tasks %s", strings.Join(args, ", "))); err != nil {
				return err
			}
			rows := [][]string{}
			results := []map[string]any{}
			for _, taskID := range args {
				response, cancelErr := session.API.CancelTask(cmd.Context(), taskID)
				if cancelErr != nil {
					return cancelErr
				}
				results = append(results, response)
				rows = append(rows, []string{taskID, util.StringValue(parse.AsMap(response["task"])["cancelled"])})
			}
			session.Store.Audit("tasks.cancel", map[string]string{"tasks": strings.Join(args, ",")}, a.cfg.Defaults.Audit)
			return a.Emit(results, output.Table{Columns: []string{"task", "cancelled"}, Rows: rows})
		},
	}
}
