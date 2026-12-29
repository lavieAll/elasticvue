package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/config"
	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/spf13/cobra"
)

func (a *App) configCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "config", Short: "Manage esctl configuration"}
	cmd.AddCommand(a.configInitCommand())
	cmd.AddCommand(a.configClusterCommand())
	cmd.AddCommand(a.configSetCommand())
	cmd.AddCommand(a.configGetCommand())
	cmd.AddCommand(a.configUnsetCommand())
	cmd.AddCommand(a.configExportCommand())
	cmd.AddCommand(a.configImportCommand())
	cmd.AddCommand(a.configTargetsCommand())
	return cmd
}

func (a *App) saveConfig() error {
	if err := a.cfg.Save(a.paths.ConfigFile); err != nil {
		return err
	}
	if !a.quiet {
		fmt.Fprintf(a.errOut, "saved config to %s\n", a.paths.ConfigFile)
	}
	return nil
}

func (a *App) configInitCommand() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create a default configuration file",
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := os.Stat(a.paths.ConfigFile); err == nil && !force {
				return es.Configf("config %q already exists, use --force to overwrite it", a.paths.ConfigFile)
			}
			a.cfg = config.Default()
			return a.saveConfig()
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing config file")
	return cmd
}

func (a *App) configClusterCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "cluster", Short: "Manage cluster profiles"}
	cmd.AddCommand(a.configClusterAddCommand())
	cmd.AddCommand(a.configClusterListCommand())
	cmd.AddCommand(a.configClusterUseCommand())
	cmd.AddCommand(a.configClusterEditCommand())
	cmd.AddCommand(a.configClusterRemoveCommand())
	cmd.AddCommand(a.configClusterTestCommand())
	cmd.AddCommand(a.configClusterImportCommand())
	return cmd
}

type clusterFlags struct {
	uri        string
	username   string
	accessKey  string
	region     string
	authType   string
	caCert     string
	insecure   bool
	proxy      string
	timeout    string
	overwrite  bool
	setCurrent bool
}

func addClusterFlags(cmd *cobra.Command, flags *clusterFlags) {
	cmd.Flags().StringVar(&flags.uri, "uri", "", "cluster uri, for example https://host:9200")
	cmd.Flags().StringVar(&flags.authType, "auth-type", "", "auth type: none, basic, api_key, aws_iam")
	cmd.Flags().StringVar(&flags.username, "username", "", "basic auth username")
	cmd.Flags().StringVar(&flags.accessKey, "access-key", "", "aws access key id")
	cmd.Flags().StringVar(&flags.region, "region", "", "aws region")
	cmd.Flags().StringVar(&flags.caCert, "ca-cert", "", "ca certificate path")
	cmd.Flags().BoolVar(&flags.insecure, "insecure", false, "skip tls verification")
	cmd.Flags().StringVar(&flags.proxy, "proxy", "", "proxy url")
	cmd.Flags().StringVar(&flags.timeout, "cluster-timeout", "", "request timeout for this cluster")
	cmd.Flags().BoolVar(&flags.overwrite, "overwrite", false, "replace an existing profile")
}

func (a *App) configClusterAddCommand() *cobra.Command {
	flags := &clusterFlags{}
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Add a cluster profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if flags.uri == "" {
				return es.Usagef("--uri is required")
			}
			auth := config.Auth{Type: flags.authType}
			if auth.Type == "" {
				switch {
				case flags.accessKey != "":
					auth.Type = "aws_iam"
				case flags.username != "":
					auth.Type = "basic"
				default:
					auth.Type = "none"
				}
			}
			auth.Username = flags.username
			auth.AccessKey = flags.accessKey
			auth.Region = flags.region
			if a.passwordOverride != "" {
				auth.Password = a.passwordOverride
				auth.Type = "basic"
			}
			if a.apiKeyOverride != "" {
				auth.APIKey = a.apiKeyOverride
				auth.Type = "api_key"
			}
			cluster := config.Cluster{
				Name: name,
				URI:  flags.uri,
				Auth: auth,
				TLS: config.TLS{
					CA:       flags.caCert,
					Insecure: flags.insecure,
				},
				Proxy:   flags.proxy,
				Timeout: flags.timeout,
			}
			if err := a.cfg.AddCluster(cluster, flags.overwrite); err != nil {
				return err
			}
			if flags.setCurrent || a.cfg.Current == "" {
				a.cfg.Current = name
			}
			return a.saveConfig()
		},
	}
	addClusterFlags(cmd, flags)
	cmd.Flags().BoolVar(&flags.setCurrent, "set-current", false, "make this cluster the current profile")
	return cmd
}

func (a *App) configClusterListCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List cluster profiles",
		RunE: func(cmd *cobra.Command, args []string) error {
			clusters := make([]map[string]any, 0, len(a.cfg.Clusters))
			table := output.Table{Columns: []string{"current", "name", "uri", "auth", "tls", "proxy"}}
			for _, cluster := range a.cfg.Clusters {
				current := ""
				if cluster.Name == a.cfg.Current {
					current = "*"
				}
				auth := cluster.Auth.Type
				if auth == "" {
					auth = "none"
				}
				tlsInfo := ""
				if cluster.TLS.Insecure {
					tlsInfo = "insecure"
				} else if cluster.TLS.CA != "" {
					tlsInfo = "custom-ca"
				}
				clusters = append(clusters, map[string]any{
					"current": current,
					"name":    cluster.Name,
					"uri":     cluster.URI,
					"auth":    auth,
					"tls":     tlsInfo,
					"proxy":   cluster.Proxy,
					"timeout": cluster.Timeout,
				})
				table.Rows = append(table.Rows, []string{current, cluster.Name, cluster.URI, auth, tlsInfo, cluster.Proxy})
			}
			return a.Emit(clusters, table)
		},
	}
}

func (a *App) configClusterUseCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "use <name>",
		Short: "Switch the current cluster profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.cfg.SetCurrent(args[0]); err != nil {
				return err
			}
			return a.saveConfig()
		},
	}
}

func (a *App) configClusterEditCommand() *cobra.Command {
	flags := &clusterFlags{}
	cmd := &cobra.Command{
		Use:   "edit <name>",
		Short: "Edit a cluster profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cluster, err := a.cfg.Cluster(args[0])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("uri") {
				cluster.URI = flags.uri
			}
			if cmd.Flags().Changed("auth-type") {
				cluster.Auth.Type = flags.authType
			}
			if cmd.Flags().Changed("username") {
				cluster.Auth.Username = flags.username
			}
			if cmd.Flags().Changed("access-key") {
				cluster.Auth.AccessKey = flags.accessKey
			}
			if cmd.Flags().Changed("region") {
				cluster.Auth.Region = flags.region
			}
			if a.passwordOverride != "" {
				cluster.Auth.Password = a.passwordOverride
				cluster.Auth.Type = "basic"
			}
			if a.apiKeyOverride != "" {
				cluster.Auth.APIKey = a.apiKeyOverride
				cluster.Auth.Type = "api_key"
			}
			if cmd.Flags().Changed("ca-cert") {
				cluster.TLS.CA = flags.caCert
			}
			if cmd.Flags().Changed("insecure") {
				cluster.TLS.Insecure = flags.insecure
			}
			if cmd.Flags().Changed("proxy") {
				cluster.Proxy = flags.proxy
			}
			if cmd.Flags().Changed("cluster-timeout") {
				cluster.Timeout = flags.timeout
			}
			return a.saveConfig()
		},
	}
	addClusterFlags(cmd, flags)
	return cmd
}

func (a *App) configClusterRemoveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a cluster profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirm(fmt.Sprintf("remove cluster profile %q", args[0])); err != nil {
				return err
			}
			if err := a.cfg.RemoveCluster(args[0]); err != nil {
				return err
			}
			return a.saveConfig()
		},
	}
}

func (a *App) configClusterTestCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "test [name]",
		Short: "Test connectivity to a cluster profile",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				a.clusterName = args[0]
			}
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			result := map[string]any{
				"name":         session.Cluster.Name,
				"uri":          session.Cluster.URI,
				"clusterName":  session.Info.ClusterName,
				"version":      session.Info.Version,
				"distribution": session.Info.Distribution,
				"status":       "ok",
			}
			table := output.Table{
				Columns: []string{"name", "cluster", "version", "distribution", "status"},
				Rows:    [][]string{{session.Cluster.Name, session.Info.ClusterName, session.Info.Version, session.Info.Distribution, "ok"}},
			}
			return a.Emit(result, table)
		},
	}
}

func (a *App) configClusterImportCommand() *cobra.Command {
	var overwrite bool
	var prefix string
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Import clusters from an elasticvue default_clusters.json",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			report, err := config.ImportPredefined(&a.cfg, args[0], config.ImportOptions{Overwrite: overwrite, DefaultPrefix: prefix})
			if err != nil {
				return err
			}
			if err := a.saveConfig(); err != nil {
				return err
			}
			return a.Emit(report, output.Table{
				Columns: []string{"imported", "skipped", "warnings"},
				Rows: [][]string{{
					strings.Join(report.Imported, ", "),
					strings.Join(report.Skipped, ", "),
					strings.Join(report.Warnings, ", "),
				}},
			})
		},
	}
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "replace existing profiles")
	cmd.Flags().StringVar(&prefix, "prefix", "", "prefix imported profile names")
	return cmd
}

var configKeys = []string{
	"output", "timeout", "max_retries", "no_color", "hide_indices_regex", "hide_node_attributes_regex",
	"document_field_max_length", "localize_timestamps", "page_size", "confirm", "audit",
}

func (a *App) configSetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set a default",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := args[0]
			value := args[1]
			switch key {
			case "output":
				if !output.IsValidFormat(value) {
					return es.Usagef("invalid output format %q", value)
				}
				a.cfg.Defaults.Output = value
			case "timeout":
				a.cfg.Defaults.Timeout = value
			case "max_retries":
				number, err := strconv.Atoi(value)
				if err != nil {
					return es.Usagef("max_retries must be a number")
				}
				a.cfg.Defaults.MaxRetries = number
			case "no_color":
				a.cfg.Defaults.NoColor = parseBool(value)
			case "hide_indices_regex":
				a.cfg.Defaults.HideIndicesRegex = value
			case "hide_node_attributes_regex":
				a.cfg.Defaults.HideNodeAttributesRegex = value
			case "document_field_max_length":
				number, err := strconv.Atoi(value)
				if err != nil {
					return es.Usagef("document_field_max_length must be a number")
				}
				a.cfg.Defaults.DocumentFieldMaxLength = number
			case "localize_timestamps":
				a.cfg.Defaults.LocalizeTimestamps = parseBool(value)
			case "page_size":
				number, err := strconv.Atoi(value)
				if err != nil {
					return es.Usagef("page_size must be a number")
				}
				a.cfg.Defaults.PageSize = number
			case "confirm":
				a.cfg.Defaults.Confirm = parseBool(value)
			case "audit":
				a.cfg.Defaults.Audit = parseBool(value)
			default:
				return es.Usagef("unknown config key %q, expected one of %s", key, strings.Join(configKeys, ", "))
			}
			return a.saveConfig()
		},
	}
}

func (a *App) configGetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "get [key]",
		Short: "Show defaults",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			values := map[string]string{
				"output":                     a.cfg.Defaults.Output,
				"timeout":                    a.cfg.Defaults.Timeout,
				"max_retries":                strconv.Itoa(a.cfg.Defaults.MaxRetries),
				"no_color":                   strconv.FormatBool(a.cfg.Defaults.NoColor),
				"hide_indices_regex":         a.cfg.Defaults.HideIndicesRegex,
				"hide_node_attributes_regex": a.cfg.Defaults.HideNodeAttributesRegex,
				"document_field_max_length":  strconv.Itoa(a.cfg.Defaults.DocumentFieldMaxLength),
				"localize_timestamps":        strconv.FormatBool(a.cfg.Defaults.LocalizeTimestamps),
				"page_size":                  strconv.Itoa(a.cfg.Defaults.PageSize),
				"confirm":                    strconv.FormatBool(a.cfg.Defaults.Confirm),
				"audit":                      strconv.FormatBool(a.cfg.Defaults.Audit),
			}
			if len(args) == 1 {
				value, ok := values[args[0]]
				if !ok {
					return es.Usagef("unknown config key %q", args[0])
				}
				return a.Emit(map[string]string{args[0]: value}, output.Table{Columns: []string{"key", "value"}, Rows: [][]string{{args[0], value}}})
			}
			table := output.Table{Columns: []string{"key", "value"}}
			result := map[string]string{}
			for _, key := range configKeys {
				result[key] = values[key]
				table.Rows = append(table.Rows, []string{key, values[key]})
			}
			return a.Emit(result, table)
		},
	}
}

func (a *App) configUnsetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "unset <key>",
		Short: "Reset a default to its built-in value",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			defaults := config.Default()
			switch args[0] {
			case "output":
				a.cfg.Defaults.Output = defaults.Defaults.Output
			case "timeout":
				a.cfg.Defaults.Timeout = defaults.Defaults.Timeout
			case "max_retries":
				a.cfg.Defaults.MaxRetries = defaults.Defaults.MaxRetries
			case "no_color":
				a.cfg.Defaults.NoColor = defaults.Defaults.NoColor
			case "hide_indices_regex":
				a.cfg.Defaults.HideIndicesRegex = defaults.Defaults.HideIndicesRegex
			case "hide_node_attributes_regex":
				a.cfg.Defaults.HideNodeAttributesRegex = defaults.Defaults.HideNodeAttributesRegex
			case "document_field_max_length":
				a.cfg.Defaults.DocumentFieldMaxLength = defaults.Defaults.DocumentFieldMaxLength
			case "localize_timestamps":
				a.cfg.Defaults.LocalizeTimestamps = defaults.Defaults.LocalizeTimestamps
			case "page_size":
				a.cfg.Defaults.PageSize = defaults.Defaults.PageSize
			case "confirm":
				a.cfg.Defaults.Confirm = defaults.Defaults.Confirm
			case "audit":
				a.cfg.Defaults.Audit = defaults.Defaults.Audit
			default:
				return es.Usagef("unknown config key %q", args[0])
			}
			return a.saveConfig()
		},
	}
}

func (a *App) configExportCommand() *cobra.Command {
	var includeSecrets bool
	var format string
	cmd := &cobra.Command{
		Use:   "export [file]",
		Short: "Export configuration as a backup",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var data []byte
			var err error
			if format == "json" {
				data, err = a.cfg.ExportJSON(includeSecrets)
			} else {
				data, err = a.cfg.ExportYAML(includeSecrets)
			}
			if err != nil {
				return err
			}
			if len(args) == 1 && args[0] != "-" {
				return config.WriteFileAtomic(args[0], data, 0o600)
			}
			_, err = a.out.Write(data)
			return err
		},
	}
	cmd.Flags().BoolVar(&includeSecrets, "include-secrets", false, "include passwords and api keys")
	cmd.Flags().StringVar(&format, "format", "yaml", "backup format: yaml or json")
	return cmd
}

func (a *App) configImportCommand() *cobra.Command {
	var overwrite bool
	var format string
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Restore configuration from a backup",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := os.ReadFile(args[0])
			if err != nil {
				return es.Configf("cannot read %q: %v", args[0], err)
			}
			report, err := a.cfg.ImportBackup(data, format, overwrite)
			if err != nil {
				return err
			}
			if err := a.saveConfig(); err != nil {
				return err
			}
			return a.Emit(report, output.Table{
				Columns: []string{"imported", "skipped"},
				Rows:    [][]string{{strings.Join(report.Imported, ", "), strings.Join(report.Skipped, ", ")}},
			})
		},
	}
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "replace existing profiles")
	cmd.Flags().StringVar(&format, "format", "yaml", "backup format: yaml or json")
	return cmd
}

func (a *App) configTargetsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "targets", Short: "Manage os monitoring targets"}
	addCmd := &cobra.Command{
		Use:   "add <name> --ssh user@host[:port]",
		Short: "Add an os monitoring target",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sshTarget, _ := cmd.Flags().GetString("ssh")
			identity, _ := cmd.Flags().GetString("identity")
			jump, _ := cmd.Flags().GetString("jump")
			urlValue, _ := cmd.Flags().GetString("url")
			if sshTarget == "" && urlValue == "" {
				return es.Usagef("--ssh or --url is required")
			}
			for _, target := range a.cfg.OSTargets {
				if target.Name == args[0] {
					return es.Configf("target %q already exists", args[0])
				}
			}
			a.cfg.OSTargets = append(a.cfg.OSTargets, config.OSTarget{
				Name: args[0], SSH: sshTarget, Identity: identity, Jump: jump, URL: urlValue,
			})
			return a.saveConfig()
		},
	}
	addCmd.Flags().String("ssh", "", "ssh target user@host[:port]")
	addCmd.Flags().String("identity", "", "ssh identity file")
	addCmd.Flags().String("jump", "", "ssh jump host")
	addCmd.Flags().String("url", "", "agent url, for example http://127.0.0.1:9977")
	cmd.AddCommand(addCmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List os monitoring targets",
		RunE: func(cmd *cobra.Command, args []string) error {
			table := output.Table{Columns: []string{"name", "ssh", "url", "identity", "jump"}}
			targets := make([]map[string]any, 0, len(a.cfg.OSTargets))
			for _, target := range a.cfg.OSTargets {
				targets = append(targets, map[string]any{
					"name": target.Name, "ssh": target.SSH, "url": target.URL,
					"identity": target.Identity, "jump": target.Jump,
				})
				table.Rows = append(table.Rows, []string{target.Name, target.SSH, target.URL, target.Identity, target.Jump})
			}
			return a.Emit(targets, table)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "remove <name>",
		Short: "Remove an os monitoring target",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			filtered := make([]config.OSTarget, 0, len(a.cfg.OSTargets))
			found := false
			for _, target := range a.cfg.OSTargets {
				if target.Name == args[0] {
					found = true
					continue
				}
				filtered = append(filtered, target)
			}
			if !found {
				return es.NotFoundf("target " + args[0] + " does not exist")
			}
			a.cfg.OSTargets = filtered
			return a.saveConfig()
		},
	})
	return cmd
}

func parseBool(value string) bool {
	parsed, err := strconv.ParseBool(strings.ToLower(value))
	if err != nil {
		return value == "yes" || value == "on" || value == "1"
	}
	return parsed
}
