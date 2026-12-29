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

func securityBase(version string) string {
	if version == "" || util.VersionAtLeast(version, "6.6.0") {
		return "_security"
	}
	return "_xpack/security"
}

func (a *App) securityCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "security", Short: "Inspect and manage security objects"}
	cmd.AddCommand(a.securityUserCommand())
	cmd.AddCommand(a.securityRoleCommand())
	cmd.AddCommand(a.securityRoleMappingCommand())
	cmd.AddCommand(a.securityWhoAmICommand())
	return cmd
}

func (a *App) securityWhoAmICommand() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the authenticated user",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Security.Available, "security apis", "elasticsearch >= 5 with security enabled"); err != nil {
				return err
			}
			body, err := session.API.WhoAmI(cmd.Context(), securityBase(session.Caps.Version))
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"username", "roles", "full_name", "email"}}
			table.Rows = append(table.Rows, []string{
				util.StringValue(body["username"]),
				util.StringValue(body["roles"]),
				util.StringValue(body["full_name"]),
				util.StringValue(body["email"]),
			})
			return a.Emit(body, table)
		},
	}
}

func (a *App) securityUserCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "user", Short: "Manage users"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List users",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Security.Users, "user management", "a non serverless cluster with security"); err != nil {
				return err
			}
			body, err := session.API.SecurityRequest(cmd.Context(), "GET", securityBase(session.Caps.Version), "user", nil)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"username", "enabled", "roles", "full_name", "email"}}
			for name, rawUser := range body {
				user := parse.AsMap(rawUser)
				table.Rows = append(table.Rows, []string{
					name, util.StringValue(user["enabled"]), util.StringValue(user["roles"]),
					util.StringValue(user["full_name"]), util.StringValue(user["email"]),
				})
			}
			return a.Emit(body, table)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "get <name>",
		Short: "Show a user",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.SecurityRequest(cmd.Context(), "GET", securityBase(session.Caps.Version), "user/"+url.PathEscape(args[0]), nil)
			if err != nil {
				return err
			}
			return a.Emit(body, output.Table{Columns: []string{"username", "details"}, Rows: [][]string{{args[0], compactJSON(body)}}})
		},
	})
	var file string
	createCmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create or update a user",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Security.Users, "user management", "a non serverless cluster with security"); err != nil {
				return err
			}
			body, err := readJSONBody(file)
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("create or update user %s", args[0])); err != nil {
				return err
			}
			response, err := session.API.SecurityRequest(cmd.Context(), "PUT", securityBase(session.Caps.Version), "user/"+url.PathEscape(args[0]), body)
			if err != nil {
				return err
			}
			session.Store.Audit("security.user.put", map[string]string{"user": args[0]}, a.cfg.Defaults.Audit)
			return a.Emit(response, output.Table{Columns: []string{"user", "created"}, Rows: [][]string{{args[0], util.StringValue(response["created"])}}})
		},
	}
	createCmd.Flags().StringVar(&file, "file", "-", "user json file")
	cmd.AddCommand(createCmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a user",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Security.Users, "user management", "a non serverless cluster with security"); err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("delete user %s", args[0])); err != nil {
				return err
			}
			response, err := session.API.SecurityRequest(cmd.Context(), "DELETE", securityBase(session.Caps.Version), "user/"+url.PathEscape(args[0]), nil)
			if err != nil {
				return err
			}
			session.Store.Audit("security.user.delete", map[string]string{"user": args[0]}, a.cfg.Defaults.Audit)
			return a.Emit(response, output.Table{Columns: []string{"user", "deleted"}, Rows: [][]string{{args[0], "true"}}})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "passwd <name>",
		Short: "Change a user password read from stdin",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Security.Users, "user management", "a non serverless cluster with security"); err != nil {
				return err
			}
			password, readErr := a.readLine()
			if readErr != nil || password == "" {
				return es.Usagef("password must be provided on stdin")
			}
			_, err = session.API.SecurityRequest(cmd.Context(), "POST", securityBase(session.Caps.Version), "user/"+url.PathEscape(args[0])+"/_password", map[string]any{"password": password})
			if err != nil {
				return err
			}
			session.Store.Audit("security.user.password", map[string]string{"user": args[0]}, a.cfg.Defaults.Audit)
			return a.Emit(map[string]any{"user": args[0], "updated": true}, output.Table{Columns: []string{"user", "updated"}, Rows: [][]string{{args[0], "true"}}})
		},
	})
	return cmd
}

func (a *App) securityRoleCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "role", Short: "Manage roles"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List roles",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Security.Users, "role management", "a non serverless cluster with security"); err != nil {
				return err
			}
			body, err := session.API.SecurityRequest(cmd.Context(), "GET", securityBase(session.Caps.Version), "role", nil)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"role", "cluster", "indices", "description"}}
			for name, rawRole := range body {
				role := parse.AsMap(rawRole)
				table.Rows = append(table.Rows, []string{
					name, util.StringValue(role["cluster"]), compactJSON(role["indices"]), util.StringValue(role["description"]),
				})
			}
			return a.Emit(body, table)
		},
	})
	var file string
	createCmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create or update a role",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Security.Users, "role management", "a non serverless cluster with security"); err != nil {
				return err
			}
			body, err := readJSONBody(file)
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("create or update role %s", args[0])); err != nil {
				return err
			}
			response, err := session.API.SecurityRequest(cmd.Context(), "PUT", securityBase(session.Caps.Version), "role/"+url.PathEscape(args[0]), body)
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{Columns: []string{"role", "created"}, Rows: [][]string{{args[0], util.StringValue(response["role"])}}})
		},
	}
	createCmd.Flags().StringVar(&file, "file", "-", "role json file")
	cmd.AddCommand(createCmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "get <name>",
		Short: "Show a role",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.SecurityRequest(cmd.Context(), "GET", securityBase(session.Caps.Version), "role/"+url.PathEscape(args[0]), nil)
			if err != nil {
				return err
			}
			return a.Emit(body, output.Table{Columns: []string{"role", "details"}, Rows: [][]string{{args[0], compactJSON(body)}}})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a role",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			if err := a.requireCap(session.Caps.Security.Users, "role management", "a non serverless cluster with security"); err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("delete role %s", args[0])); err != nil {
				return err
			}
			response, err := session.API.SecurityRequest(cmd.Context(), "DELETE", securityBase(session.Caps.Version), "role/"+url.PathEscape(args[0]), nil)
			if err != nil {
				return err
			}
			return a.Emit(response, output.Table{Columns: []string{"role", "deleted"}, Rows: [][]string{{args[0], "true"}}})
		},
	})
	return cmd
}

func (a *App) securityRoleMappingCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "role-mapping", Short: "Inspect role mappings"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List role mappings",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.SecurityRequest(cmd.Context(), "GET", securityBase(session.Caps.Version), "role_mapping", nil)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"mapping", "roles", "enabled", "rules"}}
			for name, rawMapping := range body {
				mapping := parse.AsMap(rawMapping)
				table.Rows = append(table.Rows, []string{
					name, util.StringValue(mapping["roles"]), util.StringValue(mapping["enabled"]), compactJSON(mapping["rules"]),
				})
			}
			return a.Emit(body, table)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "get <name>",
		Short: "Show a role mapping",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			body, err := session.API.SecurityRequest(cmd.Context(), "GET", securityBase(session.Caps.Version), "role_mapping/"+url.PathEscape(args[0]), nil)
			if err != nil {
				return err
			}
			return a.Emit(body, output.Table{Columns: []string{"mapping", "details"}, Rows: [][]string{{args[0], compactJSON(body)}}})
		},
	})
	return cmd
}

var _ = strings.Join
