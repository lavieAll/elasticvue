package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/api"
	"github.com/lavieAll/elasticvue/cli/internal/capabilities"
	"github.com/lavieAll/elasticvue/cli/internal/clusterinfo"
	"github.com/lavieAll/elasticvue/cli/internal/config"
	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/ossh"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/state"
	"github.com/spf13/cobra"
)

type App struct {
	cfg        config.Config
	paths      config.Paths
	configPath string
	output     *output.Options
	out        io.Writer
	errOut     io.Writer
	in         io.Reader
	isTTY      bool

	clusterName   string
	outputFlag    string
	fields        string
	noHeaders     bool
	noColor       bool
	jq            string
	timeout       time.Duration
	maxRetries    int
	maxResponse   int64
	proxy         string
	caCert        string
	clientCert    string
	clientKey     string
	insecure      bool
	yes           bool
	quiet         bool
	verbose       bool
	errorFormat   string
	noProbe       bool
	username      string
	passwordStdin bool
	apiKeyStdin   bool

	session *clusterSession
	tunnel  *ossh.Tunnel

	passwordOverride string
	apiKeyOverride   string
}

type clusterSession struct {
	API     *api.API
	Client  *es.Client
	Info    clusterinfo.Info
	Caps    capabilities.Capabilities
	Store   *state.Store
	Cluster *config.Cluster
}

func NewApp() *App {
	return &App{
		output:      output.NewOptions(),
		out:         os.Stdout,
		errOut:      os.Stderr,
		in:          os.Stdin,
		timeout:     30 * time.Second,
		maxRetries:  2,
		maxResponse: 512 * 1024 * 1024,
		errorFormat: "text",
	}
}

func Execute() int {
	app := NewApp()
	root := app.RootCommand()
	if err := root.Execute(); err != nil {
		output.PrintError(app.errOut, err, app.errorFormat)
		return es.ExitCode(err)
	}
	return es.ExitOK
}

func (a *App) RootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "esctl",
		Short:         "Elasticsearch and Linux host control tool",
		Long:          "esctl manages Elasticsearch and OpenSearch clusters and monitors Linux hosts from the command line.",
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return a.prepare(cmd)
		},
		PersistentPostRun: func(cmd *cobra.Command, args []string) {
			a.close()
		},
	}
	root.SetOut(a.out)
	root.SetErr(a.errOut)

	flags := root.PersistentFlags()
	flags.StringVarP(&a.clusterName, "cluster", "c", "", "cluster profile to use")
	flags.StringVarP(&a.outputFlag, "output", "o", "", "output format: table, json, yaml, ndjson, csv, tsv")
	flags.StringVar(&a.fields, "fields", "", "comma separated columns for table output")
	flags.BoolVar(&a.noHeaders, "no-headers", false, "do not print table headers")
	flags.BoolVar(&a.noColor, "no-color", false, "disable colored output")
	flags.StringVar(&a.jq, "jq", "", "filter json output with a jq expression")
	flags.DurationVar(&a.timeout, "timeout", 30*time.Second, "request timeout")
	flags.IntVar(&a.maxRetries, "max-retries", 2, "retries for idempotent requests")
	flags.Int64Var(&a.maxResponse, "max-response-size", 512*1024*1024, "maximum response size in bytes")
	flags.StringVar(&a.proxy, "proxy", "", "proxy url, for example socks5://127.0.0.1:1080")
	flags.StringVar(&a.caCert, "ca-cert", "", "custom ca certificate")
	flags.StringVar(&a.clientCert, "client-cert", "", "client certificate for mtls")
	flags.StringVar(&a.clientKey, "client-key", "", "client key for mtls")
	flags.BoolVar(&a.insecure, "insecure", false, "skip tls certificate verification")
	flags.BoolVar(&a.yes, "yes", false, "skip confirmation prompts")
	flags.BoolVar(&a.quiet, "quiet", false, "suppress informational output")
	flags.BoolVar(&a.verbose, "verbose", false, "print requests to stderr")
	flags.StringVar(&a.errorFormat, "error-format", "text", "error format: text or json")
	flags.BoolVar(&a.noProbe, "no-probe", false, "skip cluster version probing")
	flags.StringVar(&a.configPath, "config", "", "path to config file")
	flags.StringVar(&a.username, "username", "", "override username")
	flags.BoolVar(&a.passwordStdin, "password-stdin", false, "read password from stdin")
	flags.BoolVar(&a.apiKeyStdin, "api-key-stdin", false, "read api key from stdin")

	root.AddCommand(
		a.versionCommand(),
		a.capabilitiesCommand(),
		a.doctorCommand(),
		a.completionCommand(),
		a.configCommand(),
		a.healthCommand(),
		a.dashboardCommand(),
		a.attentionCommand(),
		a.clusterCommand(),
		a.nodesCommand(),
		a.indicesCommand(),
		a.templatesCommand(),
		a.dataStreamsCommand(),
		a.shardsCommand(),
		a.tasksCommand(),
		a.restCommand(),
		a.searchCommand(),
		a.docCommand(),
		a.sqlCommand(),
		a.esqlCommand(),
		a.snapshotsCommand(),
		a.securityCommand(),
		a.toolsCommand(),
		a.osCommand(),
	)
	return root
}

func (a *App) prepare(cmd *cobra.Command) error {
	info, _ := os.Stdout.Stat()
	a.isTTY = info != nil && (info.Mode()&os.ModeCharDevice) != 0

	if a.outputFlag != "" && !output.IsValidFormat(a.outputFlag) {
		return es.Usagef("invalid output format %q, expected one of %s", a.outputFlag, strings.Join(output.ValidFormats, ", "))
	}
	if a.errorFormat != "text" && a.errorFormat != "json" {
		return es.Usagef("invalid error format %q, expected text or json", a.errorFormat)
	}
	if a.passwordStdin && a.apiKeyStdin {
		return es.Usagef("--password-stdin and --api-key-stdin cannot be used together")
	}

	cfg, paths, err := config.Load(a.configPath)
	if err != nil {
		return err
	}
	a.cfg = cfg
	a.paths = paths
	if err := config.EnsureDir(a.paths.StateDir); err != nil {
		return err
	}

	format := a.cfg.Defaults.Output
	if format == "" {
		format = output.FormatTable
	}
	if a.outputFlag != "" {
		format = a.outputFlag
	} else if !a.isTTY {
		format = output.FormatJSON
	}
	a.output = &output.Options{
		Format:    format,
		NoHeaders: a.noHeaders,
		NoColor:   a.noColor || os.Getenv("NO_COLOR") != "",
		JQ:        a.jq,
		Out:       a.out,
		Err:       a.errOut,
	}
	if a.fields != "" {
		for _, field := range strings.Split(a.fields, ",") {
			if trimmed := strings.TrimSpace(field); trimmed != "" {
				a.output.Fields = append(a.output.Fields, trimmed)
			}
		}
	}

	if a.passwordStdin {
		value, readErr := a.readLine()
		if readErr != nil {
			return es.Configf("cannot read password from stdin: %v", readErr)
		}
		a.passwordOverride = value
	}
	if a.apiKeyStdin {
		value, readErr := a.readLine()
		if readErr != nil {
			return es.Configf("cannot read api key from stdin: %v", readErr)
		}
		a.apiKeyOverride = value
	}
	return nil
}

func (a *App) readLine() (string, error) {
	reader := bufio.NewReader(a.in)
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func (a *App) close() {
	if a.session != nil && a.session.Client != nil {
		_ = a.session.Client
	}
	if a.tunnel != nil {
		_ = a.tunnel.Close()
		a.tunnel = nil
	}
}

func (a *App) connect(cmd *cobra.Command) (*clusterSession, error) {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	if a.session != nil {
		return a.session, nil
	}
	cluster, err := a.cfg.Cluster(a.clusterName)
	if err != nil {
		return nil, err
	}
	uri := cluster.URI
	if cluster.SSHTunnel != nil {
		tunnel, local, tunnelErr := ossh.StartTunnel(ossh.TunnelOptions{
			Target:   cluster.SSHTunnel.Host,
			Identity: cluster.SSHTunnel.Identity,
			Remote:   cluster.SSHTunnel.Remote,
			Local:    cluster.SSHTunnel.Local,
			Insecure: a.insecure,
			Timeout:  a.timeout,
		})
		if tunnelErr != nil {
			return nil, tunnelErr
		}
		a.tunnel = tunnel
		uri = rewriteURI(uri, local)
	}

	timeout := a.timeout
	if !cmd.Flags().Changed("timeout") && cluster.TimeoutDuration() > 0 {
		timeout = cluster.TimeoutDuration()
	}
	if !cmd.Flags().Changed("timeout") && a.cfg.Defaults.Timeout != "" {
		if parsed, parseErr := time.ParseDuration(a.cfg.Defaults.Timeout); parseErr == nil && parsed > 0 {
			timeout = parsed
		}
	}
	maxRetries := a.maxRetries
	if !cmd.Flags().Changed("max-retries") && a.cfg.Defaults.MaxRetries > 0 {
		maxRetries = a.cfg.Defaults.MaxRetries
	}

	auth := cluster.Auth
	if a.username != "" {
		auth.Username = a.username
		if auth.Type == "" || auth.Type == "none" {
			auth.Type = es.AuthBasic
		}
	}
	if a.passwordOverride != "" {
		auth.Password = a.passwordOverride
		if auth.Type == "" || auth.Type == "none" {
			auth.Type = es.AuthBasic
		}
	}
	if a.apiKeyOverride != "" {
		auth.APIKey = a.apiKeyOverride
		auth.Type = es.AuthAPIKey
	}
	if envPassword := os.Getenv("ESCTL_PASSWORD"); envPassword != "" && auth.Password == "" {
		auth.Password = envPassword
		if auth.Type == "" || auth.Type == "none" {
			auth.Type = es.AuthBasic
		}
	}
	if envKey := os.Getenv("ESCTL_API_KEY"); envKey != "" && auth.APIKey == "" {
		auth.APIKey = envKey
		auth.Type = es.AuthAPIKey
	}
	if envAccessKey := os.Getenv("ESCTL_ACCESS_KEY"); envAccessKey != "" && auth.AccessKey == "" {
		auth.AccessKey = envAccessKey
		if auth.Type == "" || auth.Type == "none" {
			auth.Type = es.AuthAWS
		}
	}
	if envSecretKey := os.Getenv("ESCTL_SECRET_KEY"); envSecretKey != "" && auth.SecretKey == "" {
		auth.SecretKey = envSecretKey
		if auth.Type == "" || auth.Type == "none" {
			auth.Type = es.AuthAWS
		}
	}

	tlsOptions := es.TLSOptions{
		CA:         cluster.TLS.CA,
		ClientCert: cluster.TLS.ClientCert,
		ClientKey:  cluster.TLS.ClientKey,
		Insecure:   cluster.TLS.Insecure || a.insecure,
		MinVersion: cluster.TLS.MinVersion,
		ServerName: cluster.TLS.ServerName,
	}
	if a.caCert != "" {
		tlsOptions.CA = a.caCert
	}
	if a.clientCert != "" {
		tlsOptions.ClientCert = a.clientCert
	}
	if a.clientKey != "" {
		tlsOptions.ClientKey = a.clientKey
	}
	proxy := cluster.Proxy
	if a.proxy != "" {
		proxy = a.proxy
	}

	client, err := es.New(es.Options{
		URI:              uri,
		Auth:             es.Auth(auth),
		TLS:              tlsOptions,
		Proxy:            proxy,
		Timeout:          timeout,
		MaxRetries:       maxRetries,
		MaxResponseBytes: a.maxResponse,
		Verbose:          a.verbose,
		LogWriter:        a.errOut,
	})
	if err != nil {
		return nil, err
	}

	session := &clusterSession{API: api.New(client), Client: client, Cluster: cluster}
	session.Store = state.New(a.paths.StateDir, cluster.Name)
	if !a.noProbe {
		body, probeErr := session.API.Root(ctx)
		if probeErr != nil {
			return nil, probeErr
		}
		session.Info = clusterinfo.Parse(body)
		session.Caps = capabilities.Build(&session.Info)
	} else {
		session.Caps = capabilities.Build(nil)
	}
	a.session = session
	return session, nil
}

func rewriteURI(uri, local string) string {
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Scheme == "" {
		return uri
	}
	return parsed.Scheme + "://" + local
}

func (a *App) Emit(value any, table output.Table) error {
	return a.output.Emit(value, table)
}

func (a *App) requireCap(supported bool, feature, required string) error {
	if supported {
		return nil
	}
	return es.Unsupportedf(
		fmt.Sprintf("%s is not supported by this cluster (%s)", feature, required),
		"run 'esctl capabilities' to list the features that are available",
	)
}

func (a *App) confirm(action string) error {
	if !a.yes {
		if !a.isTTY {
			return es.NeedConfirmf(fmt.Sprintf("%s requires confirmation", action))
		}
		fmt.Fprintf(a.errOut, "%s, type 'yes' to continue: ", action)
		value, err := a.readLine()
		if err != nil {
			return es.NeedConfirmf(fmt.Sprintf("%s requires confirmation", action))
		}
		if strings.ToLower(value) != "yes" {
			return es.NewError(es.ExitNeedConfirm, "confirmation_required", "operation cancelled", "")
		}
	}
	a.auditConfirmed(action)
	return nil
}

func (a *App) auditConfirmed(action string) {
	if a.session == nil || a.session.Store == nil || !a.cfg.Defaults.Audit {
		return
	}
	details := map[string]string{"action": action}
	if a.session.Cluster != nil {
		details["cluster"] = a.session.Cluster.Name
	}
	_ = a.session.Store.Audit("destructive", details, true)
}

func (a *App) guardDestructivePattern(pattern string, caps capabilities.Capabilities) error {
	if !caps.DestructiveRequiresNameDefault {
		return nil
	}
	if pattern == "" || pattern == "_all" || pattern == "*" || strings.Contains(pattern, "*") {
		return es.Usagef("this cluster requires explicit index names (action.destructive_requires_name), wildcard %q is not allowed", pattern)
	}
	return nil
}

func (a *App) info(message string) {
	if a.quiet {
		return
	}
	fmt.Fprintln(a.errOut, message)
}

func parseInt(value string, fallback int) int {
	number, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return fallback
	}
	return number
}

func nonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
