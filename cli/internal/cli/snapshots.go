package cli

import (
	"fmt"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/parse"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

func (a *App) snapshotsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "snapshots", Short: "Manage snapshot repositories and snapshots"}
	cmd.AddCommand(a.snapshotsRepoCommand())
	cmd.AddCommand(a.snapshotsListCommand())
	cmd.AddCommand(a.snapshotsCreateCommand())
	cmd.AddCommand(a.snapshotsDeleteCommand())
	cmd.AddCommand(a.snapshotsRestoreCommand())
	cmd.AddCommand(a.snapshotsStatusCommand())
	cmd.AddCommand(a.snapshotsPolicyCommand())
	return cmd
}

func (a *App) snapshotsRepoCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "repo", Short: "Manage snapshot repositories"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List repositories",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.Repositories(cmd.Context())
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"name", "type", "settings"}}
			for name, rawRepo := range body {
				repo := parse.AsMap(rawRepo)
				table.Rows = append(table.Rows, []string{name, util.StringValue(repo["type"]), compactJSON(repo["settings"])})
			}
			return a.Emit(body, table)
		},
	})
	var repoType string
	var settingsFile string
	var verify bool
	createCmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if repoType == "" {
				return es.Usagef("--type is required, for example fs or s3")
			}
			body := map[string]any{"type": repoType}
			if settingsFile != "" {
				settings, readErr := readJSONFile(settingsFile)
				if readErr != nil {
					return readErr
				}
				body["settings"] = settings
			}
			if err := a.confirm(fmt.Sprintf("create repository %s", args[0])); err != nil {
				return err
			}
			response, err := session.API.CreateRepository(cmd.Context(), args[0], body, verify)
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{
				Columns: []string{"repository", "acknowledged"},
				Rows:    [][]string{{args[0], util.StringValue(response["acknowledged"])}},
			})
		},
	}
	createCmd.Flags().StringVar(&repoType, "type", "fs", "repository type")
	createCmd.Flags().StringVar(&settingsFile, "settings", "", "settings json file")
	createCmd.Flags().BoolVar(&verify, "verify", true, "verify the repository after creation")
	cmd.AddCommand(createCmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("delete repository %s", args[0])); err != nil {
				return err
			}
			response, err := session.API.DeleteRepository(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{Columns: []string{"repository", "acknowledged"}, Rows: [][]string{{args[0], util.StringValue(response["acknowledged"])}}})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "verify <name>",
		Short: "Verify a repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Snapshots.RepositoryVerify, "repository verification", "elasticsearch >= 1.4"); err != nil {
				return err
			}
			body, err := session.API.VerifyRepository(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.Emit(body, output.Table{Columns: []string{"repository", "nodes"}, Rows: [][]string{{args[0], util.StringValue(body["nodes"])}}})
		},
	})
	return cmd
}

func (a *App) snapshotsListCommand() *cobra.Command {
	var repository string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List snapshots",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if repository == "" {
				return es.Usagef("--repository is required")
			}
			body, err := session.API.Snapshots(cmd.Context(), repository)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"snapshot", "state", "indices", "start", "duration"}}
			snapshots := []map[string]any{}
			for _, rawSnapshot := range parse.AsList(body["snapshots"]) {
				snapshot := parse.AsMap(rawSnapshot)
				snapshots = append(snapshots, snapshot)
				indices := parse.AsList(snapshot["indices"])
				table.Rows = append(table.Rows, []string{
					util.StringValue(snapshot["snapshot"]),
					util.StringValue(snapshot["state"]),
					fmt.Sprintf("%d", len(indices)),
					util.StringValue(snapshot["start_time_in_millis"]),
					util.StringValue(snapshot["duration_in_millis"]),
				})
			}
			return a.Emit(snapshots, table)
		},
	}
	cmd.Flags().StringVar(&repository, "repository", "", "repository name")
	return cmd
}

func (a *App) snapshotsCreateCommand() *cobra.Command {
	var repository string
	var indices []string
	var wait bool
	cmd := &cobra.Command{
		Use:   "create <snapshot>",
		Short: "Create a snapshot",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if repository == "" {
				return es.Usagef("--repository is required")
			}
			body := map[string]any{}
			if len(indices) > 0 {
				body["indices"] = strings.Join(indices, ",")
			}
			response, err := session.API.CreateSnapshot(cmd.Context(), repository, args[0], body, wait)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"repository", "snapshot", "accepted"}}
			table.Rows = append(table.Rows, []string{repository, args[0], util.StringValue(response["accepted"])})
			return a.Emit(response, table)
		},
	}
	cmd.Flags().StringVar(&repository, "repository", "", "repository name")
	cmd.Flags().StringSliceVar(&indices, "indices", nil, "indices to snapshot")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait for completion")
	return cmd
}

func (a *App) snapshotsDeleteCommand() *cobra.Command {
	var repository string
	cmd := &cobra.Command{
		Use:   "delete <snapshot>",
		Short: "Delete a snapshot",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if repository == "" {
				return es.Usagef("--repository is required")
			}
			if err := a.confirm(fmt.Sprintf("delete snapshot %s from %s", args[0], repository)); err != nil {
				return err
			}
			response, err := session.API.DeleteSnapshot(cmd.Context(), repository, args[0])
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{Columns: []string{"repository", "snapshot", "acknowledged"}, Rows: [][]string{{repository, args[0], util.StringValue(response["acknowledged"])}}})
		},
	}
	cmd.Flags().StringVar(&repository, "repository", "", "repository name")
	return cmd
}

func (a *App) snapshotsRestoreCommand() *cobra.Command {
	var repository string
	var indices []string
	var wait bool
	cmd := &cobra.Command{
		Use:   "restore <snapshot>",
		Short: "Restore a snapshot",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if repository == "" {
				return es.Usagef("--repository is required")
			}
			body := map[string]any{}
			if len(indices) > 0 {
				body["indices"] = strings.Join(indices, ",")
			}
			if err := a.confirm(fmt.Sprintf("restore snapshot %s", args[0])); err != nil {
				return err
			}
			response, err := session.API.RestoreSnapshot(cmd.Context(), repository, args[0], body, wait)
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{Columns: []string{"repository", "snapshot", "accepted"}, Rows: [][]string{{repository, args[0], util.StringValue(response["accepted"])}}})
		},
	}
	cmd.Flags().StringVar(&repository, "repository", "", "repository name")
	cmd.Flags().StringSliceVar(&indices, "indices", nil, "indices to restore")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait for completion")
	return cmd
}

func (a *App) snapshotsStatusCommand() *cobra.Command {
	var repository string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show snapshot status",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.SnapshotStatus(cmd.Context(), repository)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"repository", "snapshot", "state", "shards", "stats"}}
			for _, rawSnapshot := range parse.AsList(body["snapshots"]) {
				snapshot := parse.AsMap(rawSnapshot)
				table.Rows = append(table.Rows, []string{
					util.StringValue(snapshot["repository"]),
					util.StringValue(snapshot["snapshot"]),
					util.StringValue(snapshot["state"]),
					util.StringValue(parse.AsMap(snapshot["shards_stats"])["total"]),
					compactJSON(snapshot["stats"]),
				})
			}
			return a.Emit(body, table)
		},
	}
	cmd.Flags().StringVar(&repository, "repository", "", "repository name")
	return cmd
}

func (a *App) snapshotsPolicyCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "policy", Short: "Manage snapshot lifecycle policies"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List slm policies",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Snapshots.SLM, "snapshot lifecycle management", "elasticsearch >= 7.4"); err != nil {
				return err
			}
			body, err := session.API.SLMPolicies(cmd.Context())
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"policy", "modified", "next_execution", "snapshots"}}
			for name, rawPolicy := range body {
				policy := parse.AsMap(rawPolicy)
				table.Rows = append(table.Rows, []string{
					name, util.StringValue(policy["modified_date"]), util.StringValue(policy["next_execution"]),
					util.StringValue(parse.AsMap(policy["stats"])["snapshots_taken"]),
				})
			}
			return a.Emit(body, table)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "get <name>",
		Short: "Show a slm policy",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Snapshots.SLM, "snapshot lifecycle management", "elasticsearch >= 7.4"); err != nil {
				return err
			}
			body, err := session.API.SLMPolicy(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.Emit(body, output.Table{Columns: []string{"policy", "values"}, Rows: [][]string{{args[0], compactJSON(body)}}})
		},
	})
	var file string
	createCmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create or update a slm policy",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Snapshots.SLM, "snapshot lifecycle management", "elasticsearch >= 7.4"); err != nil {
				return err
			}
			body, err := readJSONBody(file)
			if err != nil {
				return err
			}
			payload := map[string]any{"policy": body}
			response, err := session.API.PutSLMPolicy(cmd.Context(), args[0], payload)
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{Columns: []string{"policy", "acknowledged"}, Rows: [][]string{{args[0], util.StringValue(response["acknowledged"])}}})
		},
	}
	createCmd.Flags().StringVar(&file, "file", "-", "policy json file")
	cmd.AddCommand(createCmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a slm policy",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Snapshots.SLM, "snapshot lifecycle management", "elasticsearch >= 7.4"); err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("delete slm policy %s", args[0])); err != nil {
				return err
			}
			response, err := session.API.DeleteSLMPolicy(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{Columns: []string{"policy", "acknowledged"}, Rows: [][]string{{args[0], util.StringValue(response["acknowledged"])}}})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "execute <name>",
		Short: "Execute a slm policy now",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Snapshots.SLM, "snapshot lifecycle management", "elasticsearch >= 7.4"); err != nil {
				return err
			}
			response, err := session.API.ExecuteSLMPolicy(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{Columns: []string{"policy", "executed"}, Rows: [][]string{{args[0], "true"}}})
		},
	})
	return cmd
}
