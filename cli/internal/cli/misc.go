package cli

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/spf13/cobra"
)

var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

func (a *App) versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		RunE: func(cmd *cobra.Command, args []string) error {
			value := map[string]string{
				"version":   Version,
				"commit":    Commit,
				"date":      Date,
				"goVersion": runtime.Version(),
				"os":        runtime.GOOS,
				"arch":      runtime.GOARCH,
			}
			table := output.Table{Columns: []string{"key", "value"}}
			for _, key := range []string{"version", "commit", "date", "goVersion", "os", "arch"} {
				table.Rows = append(table.Rows, []string{key, value[key]})
			}
			return a.Emit(value, table)
		},
	}
}

func (a *App) capabilitiesCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "capabilities",
		Short: "Print the capability matrix of the current cluster",
		RunE: func(cmd *cobra.Command, args []string) error {
			session, err := a.connect(cmd)
			if err != nil {
				return err
			}
			table := output.Table{Columns: []string{"capability", "value"}}
			rows := [][2]string{
				{"version", session.Caps.Version},
				{"distribution", session.Info.Distribution},
				{"supported", strconv.FormatBool(session.Caps.Supported)},
				{"serverless", strconv.FormatBool(session.Caps.Serverless)},
				{"tasks", strconv.FormatBool(session.Caps.Tasks)},
				{"security", strconv.FormatBool(session.Caps.Security.Available)},
				{"snapshots.slm", strconv.FormatBool(session.Caps.Snapshots.SLM)},
				{"indices.openClose", strconv.FormatBool(session.Caps.Indices.OpenClose)},
				{"indices.reindex", strconv.FormatBool(session.Caps.Indices.Reindex)},
				{"indices.clone", strconv.FormatBool(session.Caps.Indices.Clone)},
				{"indices.deleteByQuery", strconv.FormatBool(session.Caps.Indices.DeleteByQuery)},
				{"indices.mappingTypes", strconv.FormatBool(session.Caps.Indices.MappingTypes)},
				{"search.fieldCaps", strconv.FormatBool(session.Caps.Search.FieldCaps)},
				{"search.esql", strconv.FormatBool(session.Caps.Search.ESQL != nil)},
				{"tools.votingExclusions", strconv.FormatBool(session.Caps.Tools.VotingExclusions)},
				{"tools.dataStreams", strconv.FormatBool(session.Caps.Tools.DataStreams)},
			}
			for _, row := range rows {
				table.Rows = append(table.Rows, []string{row[0], row[1]})
			}
			return a.Emit(session.Caps, table)
		},
	}
}

type doctorStep struct {
	Step   string `json:"step"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

func (a *App) doctorCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose connectivity, tls, authentication and ssh problems",
		RunE: func(cmd *cobra.Command, args []string) error {
			steps := []doctorStep{}
			add := func(step, status, detail string) {
				steps = append(steps, doctorStep{Step: step, Status: status, Detail: detail})
			}
			add("config", "ok", a.paths.ConfigFile)
			cluster, err := a.cfg.Cluster(a.clusterName)
			if err != nil {
				add("profile", "fail", err.Error())
				return a.emitDoctor(steps, err)
			}
			add("profile", "ok", cluster.Name+" "+cluster.URI)

			parsed, parseErr := url.Parse(cluster.URI)
			if parseErr != nil || parsed.Host == "" {
				add("uri", "fail", "invalid cluster uri")
				return a.emitDoctor(steps, es.Configf("invalid cluster uri %q", cluster.URI))
			}
			add("uri", "ok", parsed.Scheme+" "+parsed.Host)

			host := parsed.Hostname()
			port := parsed.Port()
			if port == "" {
				if parsed.Scheme == "https" {
					port = "443"
				} else {
					port = "80"
				}
			}
			ctx := cmd.Context()
			resolveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			addresses, resolveErr := net.DefaultResolver.LookupHost(resolveCtx, host)
			cancel()
			if resolveErr != nil {
				add("dns", "fail", fmt.Sprintf("cannot resolve %s: %v", host, resolveErr))
				return a.emitDoctor(steps, es.Networkf(resolveErr, fmt.Sprintf("cannot resolve %s", host)))
			}
			add("dns", "ok", fmt.Sprintf("%s -> %s", host, addresses[0]))

			address := net.JoinHostPort(host, port)
			dialCtx, cancelDial := context.WithTimeout(ctx, 5*time.Second)
			conn, dialErr := (&net.Dialer{}).DialContext(dialCtx, "tcp", address)
			cancelDial()
			if dialErr != nil {
				add("tcp", "fail", fmt.Sprintf("cannot connect to %s: %v", address, dialErr))
				return a.emitDoctor(steps, es.Networkf(dialErr, fmt.Sprintf("connection to %s failed", address)))
			}
			conn.Close()
			add("tcp", "ok", address)

			if parsed.Scheme == "https" {
				tlsConn, tlsErr := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", address, &tls.Config{
					InsecureSkipVerify: cluster.TLS.Insecure || a.insecure,
					ServerName:         cluster.TLS.ServerName,
					MinVersion:         tls.VersionTLS12,
				})
				if tlsErr != nil {
					add("tls", "fail", tlsErr.Error())
					return a.emitDoctor(steps, es.Networkf(tlsErr, "tls handshake failed, use --ca-cert or --insecure"))
				}
				state := tlsConn.ConnectionState()
				tlsConn.Close()
				add("tls", "ok", fmt.Sprintf("%s %s", tls.VersionName(state.Version), state.NegotiatedProtocol))
			} else {
				add("tls", "skip", "plain http")
			}

			if a.proxy != "" || cluster.Proxy != "" {
				add("proxy", "ok", nonEmpty(a.proxy, cluster.Proxy))
			}

			session, connectErr := a.connect(cmd)
			if connectErr != nil {
				add("http", "fail", connectErr.Error())
				return a.emitDoctor(steps, connectErr)
			}
			add("http", "ok", fmt.Sprintf("%d %s", 200, session.Info.ClusterName))
			add("version", "ok", fmt.Sprintf("%s %s", session.Info.Version, session.Info.Distribution))
			if !session.Caps.Supported {
				add("support", "warn", "distribution is not officially supported, only basic commands are guaranteed")
			}
			for _, target := range a.cfg.OSTargets {
				if target.SSH == "" {
					continue
				}
				step := "ssh " + target.Name
				sshHost := target.SSH
				if at := len(sshHost) - 1; at >= 0 {
					if index := indexByte(sshHost, '@'); index >= 0 {
						sshHost = sshHost[index+1:]
					}
				}
				if _, _, splitErr := net.SplitHostPort(sshHost); splitErr != nil {
					sshHost = net.JoinHostPort(sshHost, "22")
				}
				sshConn, sshErr := net.DialTimeout("tcp", sshHost, 3*time.Second)
				if sshErr != nil {
					add(step, "warn", sshErr.Error())
					continue
				}
				sshConn.Close()
				add(step, "ok", sshHost)
			}
			return a.emitDoctor(steps, nil)
		},
	}
}

func indexByte(value string, target byte) int {
	for index := 0; index < len(value); index++ {
		if value[index] == target {
			return index
		}
	}
	return -1
}

func (a *App) emitDoctor(steps []doctorStep, cause error) error {
	table := output.Table{Columns: []string{"step", "status", "detail"}}
	for _, step := range steps {
		table.Rows = append(table.Rows, []string{step.Step, step.Status, step.Detail})
	}
	if emitErr := a.Emit(steps, table); emitErr != nil {
		return emitErr
	}
	return cause
}

func (a *App) completionCommand() *cobra.Command {
	return &cobra.Command{
		Use:       "completion [bash|zsh|fish]",
		Short:     "Generate a shell completion script",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"bash", "zsh", "fish"},
		RunE: func(cmd *cobra.Command, args []string) error {
			root := cmd.Root()
			switch args[0] {
			case "bash":
				return root.GenBashCompletionV2(a.out, true)
			case "zsh":
				return root.GenZshCompletion(a.out)
			case "fish":
				return root.GenFishCompletion(a.out, true)
			default:
				return es.Usagef("unsupported shell %q, expected bash, zsh or fish", args[0])
			}
		},
	}
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
