package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

func (a *App) clusterWriteCommands() []*cobra.Command {
	return []*cobra.Command{
		a.clusterReadOnlyCommand(),
		a.clusterRerouteCommand(),
		a.clusterVotingExclusionsCommand(),
		a.clusterReloadSecureSettingsCommand(),
	}
}

func parseSettingValue(value string) any {
	trimmed := strings.TrimSpace(value)
	if trimmed == "null" {
		return nil
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err == nil {
		return decoded
	}
	return trimmed
}

func (a *App) clusterSettingsSetCommand() *cobra.Command {
	var overrideTransient bool
	var transientOnly bool
	cmd := &cobra.Command{
		Use:   "set key=value...",
		Short: "Change persistent cluster settings",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			values := map[string]any{}
			for _, arg := range args {
				index := strings.Index(arg, "=")
				if index <= 0 {
					return es.Usagef("setting %q must use key=value", arg)
				}
				values[arg[:index]] = parseSettingValue(arg[index+1:])
			}
			body := map[string]any{}
			details := map[string]string{}
			scopes := []string{}
			if transientOnly {
				body["transient"] = values
				details["transient"] = fmt.Sprintf("%v", values)
				scopes = append(scopes, "transient")
			} else {
				body["persistent"] = values
				details["persistent"] = fmt.Sprintf("%v", values)
				scopes = append(scopes, "persistent")
				if overrideTransient {
					body["transient"] = values
					details["transient"] = fmt.Sprintf("%v", values)
					scopes = append(scopes, "transient")
				}
			}
			if err := a.confirm(fmt.Sprintf("change cluster settings %v", values)); err != nil {
				return err
			}
			response, err := session.API.PutClusterSettings(cmd.Context(), body)
			if err != nil {
				return err
			}
			session.Store.Audit("cluster.settings.set", details, a.cfg.Defaults.Audit)
			table := output.Table{Columns: []string{"scope", "setting", "value"}}
			for _, scope := range scopes {
				for _, key := range util.SortedKeys(values) {
					table.Rows = append(table.Rows, []string{scope, key, fmt.Sprintf("%v", values[key])})
				}
			}
			return a.Emit(response, table)
		},
	}
	cmd.Flags().BoolVar(&overrideTransient, "override-transient", false, "also write the value as a transient setting")
	cmd.Flags().BoolVar(&transientOnly, "transient", false, "write only transient settings")
	return cmd
}

func (a *App) clusterSettingsResetCommand() *cobra.Command {
	var persistentOnly bool
	cmd := &cobra.Command{
		Use:   "reset key...",
		Short: "Reset cluster settings to their defaults",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			values := map[string]any{}
			for _, key := range args {
				values[key] = nil
			}
			body := map[string]any{"transient": values}
			if persistentOnly {
				body = map[string]any{"persistent": values}
			} else {
				body["persistent"] = values
			}
			if err := a.confirm(fmt.Sprintf("reset cluster settings %s", strings.Join(args, ", "))); err != nil {
				return err
			}
			response, err := session.API.PutClusterSettings(cmd.Context(), body)
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{
				Columns: []string{"reset"},
				Rows:    [][]string{{strings.Join(args, ", ")}},
			})
		},
	}
	cmd.Flags().BoolVar(&persistentOnly, "persistent", false, "reset only persistent settings")
	return cmd
}

func (a *App) clusterReadOnlyCommand() *cobra.Command {
	var allowDelete bool
	cmd := &cobra.Command{
		Use:   "read-only <on|off>",
		Short: "Enable or disable the cluster read-only block",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(util.VersionAtLeast(session.Caps.Version, "6.0.0"), "cluster read-only block", "elasticsearch >= 6.0"); err != nil {
				return err
			}
			enabled := args[0] == "on" || args[0] == "true"
			if args[0] != "on" && args[0] != "off" && args[0] != "true" && args[0] != "false" {
				return es.Usagef("expected on or off")
			}
			key := "cluster.blocks.read_only"
			if allowDelete {
				key = "cluster.blocks.read_only_allow_delete"
			}
			if err := a.confirm(fmt.Sprintf("set %s to %v", key, enabled)); err != nil {
				return err
			}
			body := map[string]any{"persistent": map[string]any{key: enabled}}
			response, err := session.API.PutClusterSettings(cmd.Context(), body)
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{
				Columns: []string{"setting", "value"},
				Rows:    [][]string{{key, fmt.Sprintf("%v", enabled)}},
			})
		},
	}
	cmd.Flags().BoolVar(&allowDelete, "allow-delete", false, "use read_only_allow_delete instead of read_only")
	return cmd
}

func (a *App) clusterRerouteCommand() *cobra.Command {
	var move []string
	var allocate []string
	var cancel []string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "reroute",
		Short: "Move, allocate or cancel shards",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			commands := []any{}
			for _, value := range move {
				parts := strings.Split(value, ":")
				if len(parts) != 4 {
					return es.Usagef("--move expects index:shard:from_node:to_node, got %q", value)
				}
				commands = append(commands, map[string]any{"move": map[string]any{
					"index": parts[0], "shard": parseInt(parts[1], 0), "from_node": parts[2], "to_node": parts[3],
				}})
			}
			for _, value := range allocate {
				parts := strings.Split(value, ":")
				if len(parts) != 3 {
					return es.Usagef("--allocate expects index:shard:node, got %q", value)
				}
				commands = append(commands, map[string]any{"allocate_replica": map[string]any{
					"index": parts[0], "shard": parseInt(parts[1], 0), "node": parts[2],
				}})
			}
			for _, value := range cancel {
				parts := strings.Split(value, ":")
				if len(parts) != 3 {
					return es.Usagef("--cancel expects index:shard:node, got %q", value)
				}
				commands = append(commands, map[string]any{"cancel": map[string]any{
					"index": parts[0], "shard": parseInt(parts[1], 0), "node": parts[2],
				}})
			}
			if len(commands) == 0 {
				return es.Usagef("provide at least one of --move, --allocate or --cancel")
			}
			body := map[string]any{"commands": commands}
			if !dryRun {
				if err := a.confirm("reroute shards"); err != nil {
					return err
				}
			}
			response, err := session.API.Reroute(cmd.Context(), body, dryRun)
			if err != nil {
				return err
			}
			session.Store.Audit("cluster.reroute", map[string]string{"commands": fmt.Sprintf("%v", commands)}, a.cfg.Defaults.Audit)
			rows := [][]string{}
			if list, ok := response["explanations"].([]any); ok {
				for _, item := range list {
					explanation := structToMap(item)
					rows = append(rows, []string{
						util.StringValue(explanation["index"]),
						util.StringValue(explanation["shard"]),
						util.StringValue(explanation["command"]),
						util.StringValue(explanation["node"]),
					})
				}
			}
			if len(rows) == 0 {
				rows = append(rows, []string{"-", "-", "dry_run", util.StringValue(response["acknowledged"])})
			}
			return a.Emit(response, output.Table{Columns: []string{"index", "shard", "command", "node"}, Rows: rows})
		},
	}
	cmd.Flags().StringArrayVar(&move, "move", nil, "move a shard: index:shard:from_node:to_node")
	cmd.Flags().StringArrayVar(&allocate, "allocate", nil, "allocate a replica: index:shard:node")
	cmd.Flags().StringArrayVar(&cancel, "cancel", nil, "cancel an allocation: index:shard:node")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "explain the command without executing it")
	return cmd
}

func structToMap(value any) map[string]any {
	if mapped, ok := value.(map[string]any); ok {
		return mapped
	}
	return map[string]any{}
}

func (a *App) clusterVotingExclusionsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "voting-exclusions", Short: "Manage voting configuration exclusions"}
	var nodeIDs string
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List current voting exclusions",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.ClusterState(cmd.Context(), "metadata")
			if err != nil {
				return err
			}
			metadata := parse.AsMap(body["metadata"])
			exclusions := parse.AsMap(metadata["cluster_voting_config_exclusions"])
			table := output.Table{Columns: []string{"node_id", "node_name"}}
			for _, item := range parse.AsList(exclusions["voting_config_exclusions"]) {
				entry := structToMap(item)
				table.Rows = append(table.Rows, []string{util.StringValue(entry["node_id"]), util.StringValue(entry["node_name"])})
			}
			return a.Emit(exclusions, table)
		},
	}
	addCmd := &cobra.Command{
		Use:   "add <node_id>...",
		Short: "Add nodes to the voting exclusions",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Tools.VotingExclusions, "voting exclusions", "elasticsearch >= 7.8"); err != nil {
				return err
			}
			if err := a.confirm("add voting configuration exclusions"); err != nil {
				return err
			}
			body, err := session.API.VotingExclusions(cmd.Context(), "add", strings.Join(args, ","))
			if err != nil {
				return err
			}
			return a.Emit(body, output.Table{Columns: []string{"excluded"}, Rows: [][]string{{strings.Join(args, ", ")}}})
		},
	}
	clearCmd := &cobra.Command{
		Use:   "clear",
		Short: "Clear all voting exclusions",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Tools.VotingExclusions, "voting exclusions", "elasticsearch >= 7.8"); err != nil {
				return err
			}
			if err := a.confirm("clear voting configuration exclusions"); err != nil {
				return err
			}
			body, err := session.API.VotingExclusions(cmd.Context(), "clear", "")
			if err != nil {
				return err
			}
			return a.Emit(body, output.Table{Columns: []string{"status"}, Rows: [][]string{{"cleared"}}})
		},
	}
	listCmd.Flags().StringVar(&nodeIDs, "node-ids", "", "unused")
	cmd.AddCommand(listCmd, addCmd, clearCmd)
	return cmd
}

func (a *App) clusterReloadSecureSettingsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "reload-secure-settings",
		Short: "Reload the keystore on all nodes",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.confirm("reload secure settings on all nodes"); err != nil {
				return err
			}
			body, err := session.API.Raw(cmd.Context(), "POST", "_nodes/reload_secure_settings", url.Values{}, []byte("{}"))
			if err != nil {
				return err
			}
			decoded, decodeErr := es.DecodeObject(body)
			if decodeErr != nil {
				return decodeErr
			}
			return a.Emit(decoded, output.Table{Columns: []string{"status"}, Rows: [][]string{{"reloaded"}}})
		},
	}
}
