package cli

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/agent"
	"github.com/lavieAll/elasticvue/cli/internal/es"
	"github.com/lavieAll/elasticvue/cli/internal/oscollect"
	"github.com/lavieAll/elasticvue/cli/internal/ossh"
	"github.com/lavieAll/elasticvue/cli/internal/output"
	"github.com/lavieAll/elasticvue/cli/internal/util"
	"github.com/spf13/cobra"
)

type osTarget struct {
	Name       string
	Kind       string
	SSH        string
	Identity   string
	Jump       string
	KnownHosts string
	URL        string
	Root       string
}

type osSource interface {
	Label() string
	Snapshot(previous *oscollect.Snapshot) (*oscollect.Snapshot, error)
	Close()
}

type localSource struct {
	collector *oscollect.Collector
}

func (s *localSource) Label() string {
	return "local"
}

func (s *localSource) Snapshot(previous *oscollect.Snapshot) (*oscollect.Snapshot, error) {
	if previous == nil {
		return s.collector.Snapshot()
	}
	return s.collector.Sample(previous)
}

func (s *localSource) Close() {}

type sshSource struct {
	client *ossh.Client
	ctx    context.Context
	label  string
}

func (s *sshSource) Label() string {
	return s.label
}

func (s *sshSource) Snapshot(previous *oscollect.Snapshot) (*oscollect.Snapshot, error) {
	return s.client.Snapshot(s.ctx, previous)
}

func (s *sshSource) Close() {
	s.client.Close()
}

type agentSource struct {
	url    string
	client *http.Client
}

func (s *agentSource) Label() string {
	return s.url
}

func (s *agentSource) Snapshot(previous *oscollect.Snapshot) (*oscollect.Snapshot, error) {
	response, err := s.client.Get(strings.TrimSuffix(s.url, "/") + "/v1/snapshot")
	if err != nil {
		return nil, es.Networkf(err, "cannot reach esctl agent at "+s.url)
	}
	defer response.Body.Close()
	data, err := es.ReadLimited(response.Body, 16*1024*1024)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, es.FromResponse(response.StatusCode, "GET", "/v1/snapshot", data)
	}
	var snapshot oscollect.Snapshot
	if err := es.DecodeJSON(data, &snapshot); err != nil {
		return nil, err
	}
	if previous != nil {
		snapshot.Warmup = false
	}
	return &snapshot, nil
}

func (s *agentSource) Close() {}

func (a *App) osCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "os", Short: "Monitor linux hosts without elasticsearch"}
	var targets []string
	var identity string
	var jump string
	var knownHosts string
	var sshInsecure bool
	var root string
	persistent := cmd.PersistentFlags()
	persistent.StringArrayVar(&targets, "target", nil, "monitoring target: local, ssh://user@host[:port], agent url or configured target name")
	persistent.StringVar(&identity, "identity", "", "ssh identity file")
	persistent.StringVar(&jump, "jump", "", "ssh jump host")
	persistent.StringVar(&knownHosts, "known-hosts", "", "ssh known_hosts file")
	persistent.BoolVar(&sshInsecure, "ssh-insecure", false, "skip ssh host key verification")
	persistent.StringVar(&root, "root", "/", "filesystem root used for local collection")

	resolve := func() ([]osTarget, error) {
		return a.resolveOSTargets(targets, identity, jump, knownHosts, sshInsecure, root)
	}
	cmd.AddCommand(a.osSnapshotCommand(resolve))
	cmd.AddCommand(a.osWatchCommand(resolve))
	cmd.AddCommand(a.osTopCommand(resolve))
	cmd.AddCommand(a.osDiskCommand(resolve))
	cmd.AddCommand(a.osNetCommand(resolve))
	cmd.AddCommand(a.osProcessCommand(resolve))
	cmd.AddCommand(a.osInventoryCommand())
	cmd.AddCommand(a.agentCommand())
	return cmd
}

func (a *App) resolveOSTargets(names []string, identity, jump, knownHosts string, insecure bool, root string) ([]osTarget, error) {
	if len(names) == 0 {
		return []osTarget{{Name: "local", Kind: "local", Root: root}}, nil
	}
	resolved := []osTarget{}
	for _, name := range names {
		switch {
		case name == "local":
			resolved = append(resolved, osTarget{Name: "local", Kind: "local", Root: root})
		case strings.HasPrefix(name, "ssh://"):
			resolved = append(resolved, osTarget{
				Name: name, Kind: "ssh", SSH: strings.TrimPrefix(name, "ssh://"),
				Identity: identity, Jump: jump, KnownHosts: knownHosts,
			})
		case strings.HasPrefix(name, "http://") || strings.HasPrefix(name, "https://"):
			resolved = append(resolved, osTarget{Name: name, Kind: "agent", URL: name})
		default:
			found := false
			for _, target := range a.cfg.OSTargets {
				if target.Name != name {
					continue
				}
				entry := osTarget{Name: target.Name}
				switch {
				case target.SSH != "":
					entry.Kind = "ssh"
					entry.SSH = target.SSH
					entry.Identity = nonEmpty(identity, target.Identity)
					entry.Jump = nonEmpty(jump, target.Jump)
					entry.KnownHosts = nonEmpty(knownHosts, target.KnownHosts)
				case target.URL != "":
					entry.Kind = "agent"
					entry.URL = target.URL
				default:
					entry.Kind = "local"
					entry.Root = root
				}
				resolved = append(resolved, entry)
				found = true
			}
			if !found {
				return nil, es.NotFoundf("os target " + name + " is not configured, run: esctl config targets list")
			}
		}
	}
	for index := range resolved {
		if resolved[index].Kind == "ssh" && insecure {
			resolved[index].KnownHosts = "INSECURE"
		}
	}
	return resolved, nil
}

func (a *App) openSource(ctx context.Context, target osTarget) (osSource, error) {
	switch target.Kind {
	case "ssh":
		client, err := ossh.Dial(ossh.Options{
			Target:     target.SSH,
			Identity:   target.Identity,
			Jump:       target.Jump,
			KnownHosts: target.KnownHosts,
			Insecure:   target.KnownHosts == "INSECURE",
			Timeout:    a.timeout,
		})
		if err != nil {
			return nil, err
		}
		return &sshSource{client: client, ctx: ctx, label: client.Target()}, nil
	case "agent":
		return &agentSource{url: target.URL, client: &http.Client{Timeout: a.timeout}}, nil
	default:
		collector := oscollect.NewCollector(target.Root)
		return &localSource{collector: collector}, nil
	}
}

func (a *App) osThresholds() oscollect.Thresholds {
	thresholds := a.cfg.Thresholds
	return oscollect.Thresholds{
		CPUWarn: thresholds.CPUWarn, CPUCrit: thresholds.CPUCrit,
		MemAvailWarn: thresholds.MemAvailWarn, MemAvailCrit: thresholds.MemAvailCrit,
		DiskWarn: thresholds.DiskWarn, DiskCrit: thresholds.DiskCrit,
		IOWarn: thresholds.IOWarn, IOCrit: thresholds.IOCrit,
	}
}

func snapshotTable(snapshots []hostSnapshot) output.Table {
	table := output.Table{Columns: []string{"host", "cpu", "load1", "memory", "swap", "disk", "rx", "tx", "os", "kernel"}}
	for _, entry := range snapshots {
		snapshot := entry.Snapshot
		rx := 0.0
		tx := 0.0
		hasRate := false
		for _, iface := range snapshot.Network.Interfaces {
			if iface.RxBytesPerSec != nil {
				rx += *iface.RxBytesPerSec
				hasRate = true
			}
			if iface.TxBytesPerSec != nil {
				tx += *iface.TxBytesPerSec
				hasRate = true
			}
		}
		rxText := "-"
		txText := "-"
		if hasRate {
			rxText = util.PrettyBytes(int64(rx)) + "/s"
			txText = util.PrettyBytes(int64(tx)) + "/s"
		}
		disk := 0.0
		hasDisk := false
		for _, filesystem := range oscollect.PrimaryFilesystems(snapshot) {
			if filesystem.UsedPercent != nil && *filesystem.UsedPercent > disk {
				disk = *filesystem.UsedPercent
				hasDisk = true
			}
		}
		diskText := "-"
		if hasDisk {
			diskText = fmt.Sprintf("%.1f%%", disk)
		}
		table.Rows = append(table.Rows, []string{
			entry.Label,
			fmt.Sprintf("%.1f%%", snapshot.CPU.UsagePercent),
			fmt.Sprintf("%.2f", snapshot.Load.Load1),
			fmt.Sprintf("%.1f%%", snapshot.Memory.UsedPercent),
			fmt.Sprintf("%.1f%%", snapshot.Memory.SwapUsedPercent),
			diskText,
			rxText,
			txText,
			snapshot.Host.OS,
			util.Truncate(snapshot.Host.Kernel, 40),
		})
	}
	return table
}

type hostSnapshot struct {
	Label    string
	Snapshot *oscollect.Snapshot
	Issues   []oscollect.Issue
}

func (a *App) collectTargets(ctx context.Context, targets []osTarget) ([]hostSnapshot, []osSource, error) {
	results := []hostSnapshot{}
	sources := []osSource{}
	thresholds := a.osThresholds()
	for _, target := range targets {
		source, err := a.openSource(ctx, target)
		if err != nil {
			for _, opened := range sources {
				opened.Close()
			}
			return nil, nil, err
		}
		sources = append(sources, source)
		snapshot, err := source.Snapshot(nil)
		if err != nil {
			for _, opened := range sources {
				opened.Close()
			}
			return nil, nil, err
		}
		label := target.Name
		if label == "" || label == "local" {
			label = snapshot.Host.Hostname
			if label == "" {
				label = "local"
			}
		}
		results = append(results, hostSnapshot{Label: label, Snapshot: snapshot, Issues: oscollect.EvaluateSnapshot(snapshot, thresholds)})
	}
	return results, sources, nil
}

func (a *App) osSnapshotCommand(resolve func() ([]osTarget, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "snapshot",
		Short: "Collect a single host snapshot",
		RunE: func(cmd *cobra.Command, args []string) error {
			targets, err := resolve()
			if err != nil {
				return err
			}
			results, sources, err := a.collectTargets(cmd.Context(), targets)
			if err != nil {
				return err
			}
			defer func() {
				for _, source := range sources {
					source.Close()
				}
			}()
			return a.emitSnapshots(results)
		},
	}
}

func (a *App) emitSnapshots(results []hostSnapshot) error {
	if len(results) == 1 {
		return a.Emit(results[0].Snapshot, snapshotTable(results))
	}
	values := make([]*oscollect.Snapshot, 0, len(results))
	for _, entry := range results {
		values = append(values, entry.Snapshot)
	}
	return a.Emit(values, snapshotTable(results))
}

func (a *App) osWatchCommand(resolve func() ([]osTarget, error)) *cobra.Command {
	var interval time.Duration
	var count int
	var failOn string
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Sample host metrics repeatedly",
		RunE: func(cmd *cobra.Command, args []string) error {
			targets, err := resolve()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			sources := []osSource{}
			for _, target := range targets {
				source, openErr := a.openSource(ctx, target)
				if openErr != nil {
					for _, opened := range sources {
						opened.Close()
					}
					return openErr
				}
				sources = append(sources, source)
			}
			defer func() {
				for _, source := range sources {
					source.Close()
				}
			}()
			previous := map[string]*oscollect.Snapshot{}
			iteration := 0
			lastSeverity := ""
			for {
				results := []hostSnapshot{}
				for index, source := range sources {
					snapshot, sampleErr := source.Snapshot(previous[source.Label()])
					if sampleErr != nil {
						return sampleErr
					}
					previous[source.Label()] = snapshot
					label := targets[index].Name
					if label == "" || label == "local" {
						label = snapshot.Host.Hostname
					}
					results = append(results, hostSnapshot{
						Label: label, Snapshot: snapshot, Issues: oscollect.EvaluateSnapshot(snapshot, a.osThresholds()),
					})
				}
				if err := a.emitSnapshots(results); err != nil {
					return err
				}
				for _, entry := range results {
					if severity := oscollect.MaxIssueSeverity(entry.Issues); severity != "" {
						if lastSeverity == "" || severity == "critical" {
							lastSeverity = severity
						}
					}
				}
				iteration++
				if count > 0 && iteration >= count {
					break
				}
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(interval):
				}
			}
			if failOn != "" && lastSeverity != "" && severityAtLeast(lastSeverity, failOn) {
				return es.NewError(es.ExitUnhealthy, "unhealthy", fmt.Sprintf("host metrics reached %s", lastSeverity), "")
			}
			return nil
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", 2*time.Second, "sampling interval")
	cmd.Flags().IntVar(&count, "count", 0, "number of samples, 0 means unlimited")
	cmd.Flags().StringVar(&failOn, "fail-on", "", "exit with code 7 when metrics reach this severity: warning or critical")
	return cmd
}

func severityAtLeast(severity, threshold string) bool {
	rank := map[string]int{"critical": 0, "warning": 1}
	left, leftOK := rank[severity]
	right, rightOK := rank[threshold]
	if !leftOK || !rightOK {
		return false
	}
	return left <= right
}

func (a *App) osTopCommand(resolve func() ([]osTarget, error)) *cobra.Command {
	var by string
	var limit int
	cmd := &cobra.Command{
		Use:   "top",
		Short: "Show the busiest processes",
		RunE: func(cmd *cobra.Command, args []string) error {
			targets, err := resolve()
			if err != nil {
				return err
			}
			results, sources, err := a.collectTargets(cmd.Context(), targets)
			if err != nil {
				return err
			}
			defer func() {
				for _, source := range sources {
					source.Close()
				}
			}()
			table := output.Table{Columns: []string{"host", "pid", "name", "user", "state", "cpu", "rss", "fds", "command"}}
			all := []map[string]any{}
			for _, entry := range results {
				processes := append([]oscollect.ProcessInfo(nil), entry.Snapshot.Processes...)
				sort.Slice(processes, func(left, right int) bool {
					return processMetric(processes[left], by) > processMetric(processes[right], by)
				})
				if limit > 0 && len(processes) > limit {
					processes = processes[:limit]
				}
				for _, process := range processes {
					cpu := "-"
					if process.CPUPercent != nil {
						cpu = fmt.Sprintf("%.1f%%", *process.CPUPercent)
					}
					rss := "-"
					if process.RSSBytes != nil {
						rss = util.PrettyBytes(*process.RSSBytes)
					}
					fds := "-"
					if process.FDs != nil {
						fds = strconv.Itoa(*process.FDs)
					}
					table.Rows = append(table.Rows, []string{
						entry.Label, strconv.Itoa(process.PID), process.Name, process.User, process.State,
						cpu, rss, fds, util.Truncate(process.Command, 80),
					})
					all = append(all, map[string]any{
						"host": entry.Label, "pid": process.PID, "name": process.Name, "user": process.User,
						"cpuPercent": process.CPUPercent, "rssBytes": process.RSSBytes, "fds": process.FDs,
					})
				}
			}
			return a.Emit(all, table)
		},
	}
	cmd.Flags().StringVar(&by, "by", "cpu", "sort by: cpu, rss or fds")
	cmd.Flags().IntVar(&limit, "limit", 10, "number of processes per host")
	return cmd
}

func processMetric(process oscollect.ProcessInfo, by string) float64 {
	switch by {
	case "rss":
		if process.RSSBytes != nil {
			return float64(*process.RSSBytes)
		}
	case "fds":
		if process.FDs != nil {
			return float64(*process.FDs)
		}
	default:
		if process.CPUPercent != nil {
			return *process.CPUPercent
		}
	}
	return -1
}

func (a *App) osDiskCommand(resolve func() ([]osTarget, error)) *cobra.Command {
	var filesystemsOnly bool
	cmd := &cobra.Command{
		Use:   "disk",
		Short: "Show disk and filesystem usage",
		RunE: func(cmd *cobra.Command, args []string) error {
			targets, err := resolve()
			if err != nil {
				return err
			}
			results, sources, err := a.collectTargets(cmd.Context(), targets)
			if err != nil {
				return err
			}
			defer func() {
				for _, source := range sources {
					source.Close()
				}
			}()
			table := output.Table{Columns: []string{"host", "kind", "name", "mount", "type", "used", "total", "percent", "util", "read", "write"}}
			values := []map[string]any{}
			for _, entry := range results {
				for _, filesystem := range entry.Snapshot.Filesystems {
					table.Rows = append(table.Rows, []string{
						entry.Label, "filesystem", filesystem.Device, filesystem.Mount, filesystem.Type,
						util.PrettyBytes(filesystem.UsedBytes), util.PrettyBytes(filesystem.TotalBytes),
						util.FormatPercent(filesystem.UsedPercent), "-", "-", "-",
					})
				}
				if filesystemsOnly {
					continue
				}
				for _, disk := range entry.Snapshot.Disks {
					read := "-"
					write := "-"
					if disk.ReadBytesPerSec != nil {
						read = util.PrettyBytes(int64(*disk.ReadBytesPerSec)) + "/s"
					}
					if disk.WriteBytesPerSec != nil {
						write = util.PrettyBytes(int64(*disk.WriteBytesPerSec)) + "/s"
					}
					table.Rows = append(table.Rows, []string{
						entry.Label, "device", disk.Name, "-", "-",
						util.PrettyBytes(disk.ReadBytes), util.PrettyBytes(disk.WriteBytes),
						"-", util.FormatPercent(disk.IOUtilPercent), read, write,
					})
				}
				values = append(values, map[string]any{"host": entry.Label, "snapshot": entry.Snapshot})
			}
			return a.Emit(values, table)
		},
	}
	cmd.Flags().BoolVar(&filesystemsOnly, "filesystems", false, "only show filesystems")
	return cmd
}

func (a *App) osNetCommand(resolve func() ([]osTarget, error)) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "net",
		Short: "Show network interface counters",
		RunE: func(cmd *cobra.Command, args []string) error {
			targets, err := resolve()
			if err != nil {
				return err
			}
			results, sources, err := a.collectTargets(cmd.Context(), targets)
			if err != nil {
				return err
			}
			defer func() {
				for _, source := range sources {
					source.Close()
				}
			}()
			table := output.Table{Columns: []string{"host", "interface", "rx", "tx", "rx_total", "tx_total", "errors", "dropped"}}
			values := []map[string]any{}
			for _, entry := range results {
				for _, iface := range entry.Snapshot.Network.Interfaces {
					rx := "-"
					tx := "-"
					if iface.RxBytesPerSec != nil {
						rx = util.PrettyBytes(int64(*iface.RxBytesPerSec)) + "/s"
					}
					if iface.TxBytesPerSec != nil {
						tx = util.PrettyBytes(int64(*iface.TxBytesPerSec)) + "/s"
					}
					table.Rows = append(table.Rows, []string{
						entry.Label, iface.Name, rx, tx,
						util.PrettyBytes(iface.RxBytes), util.PrettyBytes(iface.TxBytes),
						strconv.FormatInt(iface.RxErrors+iface.TxErrors, 10),
						strconv.FormatInt(iface.RxDropped+iface.TxDropped, 10),
					})
				}
				values = append(values, map[string]any{"host": entry.Label, "network": entry.Snapshot.Network})
			}
			return a.Emit(values, table)
		},
	}
	return cmd
}

func (a *App) osProcessCommand(resolve func() ([]osTarget, error)) *cobra.Command {
	var pattern string
	cmd := &cobra.Command{
		Use:   "process",
		Short: "Show processes matching a pattern",
		RunE: func(cmd *cobra.Command, args []string) error {
			targets, err := resolve()
			if err != nil {
				return err
			}
			results, sources, err := a.collectTargets(cmd.Context(), targets)
			if err != nil {
				return err
			}
			defer func() {
				for _, source := range sources {
					source.Close()
				}
			}()
			table := output.Table{Columns: []string{"host", "pid", "name", "user", "cpu", "rss", "fds", "elasticsearch", "command"}}
			values := []map[string]any{}
			for _, entry := range results {
				for _, process := range entry.Snapshot.Processes {
					if pattern != "" && !strings.Contains(strings.ToLower(process.Name+" "+process.Command), strings.ToLower(pattern)) {
						continue
					}
					cpu := "-"
					if process.CPUPercent != nil {
						cpu = fmt.Sprintf("%.1f%%", *process.CPUPercent)
					}
					rss := "-"
					if process.RSSBytes != nil {
						rss = util.PrettyBytes(*process.RSSBytes)
					}
					fds := "-"
					if process.FDs != nil {
						fds = strconv.Itoa(*process.FDs)
					}
					table.Rows = append(table.Rows, []string{
						entry.Label, strconv.Itoa(process.PID), process.Name, process.User, cpu, rss, fds,
						strconv.FormatBool(process.Elasticsearch), util.Truncate(process.Command, 80),
					})
					values = append(values, map[string]any{"host": entry.Label, "process": process})
				}
			}
			return a.Emit(values, table)
		},
	}
	cmd.Flags().StringVar(&pattern, "pattern", "", "match against process name and command line")
	return cmd
}

func (a *App) osInventoryCommand() *cobra.Command {
	var fromCluster bool
	var cluster string
	cmd := &cobra.Command{
		Use:   "inventory",
		Short: "List monitoring targets and cluster nodes",
		RunE: func(cmd *cobra.Command, args []string) error {
			type inventoryEntry struct {
				Name      string `json:"name"`
				Kind      string `json:"kind"`
				Address   string `json:"address"`
				Reachable bool   `json:"reachable"`
				Source    string `json:"source"`
				Node      string `json:"node,omitempty"`
			}
			entries := []inventoryEntry{}
			for _, target := range a.cfg.OSTargets {
				entry := inventoryEntry{Name: target.Name, Kind: "local", Source: "config"}
				if target.SSH != "" {
					entry.Kind = "ssh"
					entry.Address = target.SSH
				} else if target.URL != "" {
					entry.Kind = "agent"
					entry.Address = target.URL
				}
				entries = append(entries, entry)
			}
			if fromCluster {
				previous := a.clusterName
				if cluster != "" {
					a.clusterName = cluster
				}
				session, err := a.connect(cmd)
				a.clusterName = previous
				if err != nil {
					return err
				}
				rows, err := session.API.CatNodes(cmd.Context(), []string{"id", "name", "ip"}, nil)
				if err != nil {
					return err
				}
				for _, row := range rows {
					entries = append(entries, inventoryEntry{
						Name: util.StringValue(row["name"]), Kind: "es-node",
						Address: util.StringValue(row["ip"]), Source: "cluster",
						Node: util.StringValue(row["name"]),
					})
				}
			}
			checked := []map[string]any{}
			for _, entry := range entries {
				reachable := false
				switch entry.Kind {
				case "ssh":
					address := entry.Address
					if index := strings.LastIndex(address, "@"); index >= 0 {
						address = address[index+1:]
					}
					if _, _, splitErr := net.SplitHostPort(address); splitErr != nil {
						address = net.JoinHostPort(address, "22")
					}
					conn, dialErr := net.DialTimeout("tcp", address, time.Second)
					if dialErr == nil {
						reachable = true
						conn.Close()
					}
				case "agent":
					client := &http.Client{Timeout: 2 * time.Second}
					if response, getErr := client.Get(strings.TrimSuffix(entry.Address, "/") + "/healthz"); getErr == nil {
						reachable = response.StatusCode == http.StatusOK
						response.Body.Close()
					}
				default:
					reachable = true
				}
				checked = append(checked, map[string]any{
					"name": entry.Name, "kind": entry.Kind, "address": entry.Address,
					"reachable": reachable, "source": entry.Source, "node": entry.Node,
				})
			}
			table := output.Table{Columns: []string{"name", "kind", "address", "reachable", "source", "node"}}
			for _, entry := range checked {
				table.Rows = append(table.Rows, []string{
					util.StringValue(entry["name"]), util.StringValue(entry["kind"]), util.StringValue(entry["address"]),
					strconv.FormatBool(entry["reachable"].(bool)), util.StringValue(entry["source"]), util.StringValue(entry["node"]),
				})
			}
			return a.Emit(checked, table)
		},
	}
	cmd.Flags().BoolVar(&fromCluster, "from-cluster", false, "include nodes of the current elasticsearch cluster")
	cmd.Flags().StringVar(&cluster, "cluster-name", "", "cluster profile used with --from-cluster")
	return cmd
}

func (a *App) agentCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "agent", Short: "Run or query the optional os agent"}
	var listen string
	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the monitoring agent",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithCancel(cmd.Context())
			defer cancel()
			signals := make(chan os.Signal, 1)
			signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
			go func() {
				<-signals
				cancel()
			}()
			a.info(fmt.Sprintf("esctl agent listening on http://%s", listen))
			return agent.New(listen).Run(ctx)
		},
	}
	serveCmd.Flags().StringVar(&listen, "listen", "127.0.0.1:9977", "listen address, keep it on loopback unless you protect it")
	cmd.AddCommand(serveCmd)

	var urlValue string
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Check agent health",
		RunE: func(cmd *cobra.Command, args []string) error {
			client := &http.Client{Timeout: a.timeout}
			response, err := client.Get(strings.TrimSuffix(urlValue, "/") + "/healthz")
			if err != nil {
				return es.Networkf(err, "cannot reach esctl agent at "+urlValue)
			}
			defer response.Body.Close()
			data, _ := es.ReadLimited(response.Body, 1024*1024)
			decoded, decodeErr := es.DecodeObject(data)
			if decodeErr != nil {
				return decodeErr
			}
			table := output.Table{Columns: []string{"status", "time"}, Rows: [][]string{{util.StringValue(decoded["status"]), util.StringValue(decoded["time"])}}}
			return a.Emit(decoded, table)
		},
	}
	statusCmd.Flags().StringVar(&urlValue, "url", "http://127.0.0.1:9977", "agent url")
	cmd.AddCommand(statusCmd)

	var binary, unitDir string
	var apply bool
	installCmd := &cobra.Command{
		Use:   "install",
		Short: "Print or install a systemd unit",
		RunE: func(cmd *cobra.Command, args []string) error {
			executable := binary
			if executable == "" {
				current, err := os.Executable()
				if err != nil {
					return es.Configf("cannot determine the current binary, use --binary")
				}
				executable = current
			}
			unit := fmt.Sprintf(`[Unit]
Description=esctl monitoring agent
After=network-online.target

[Service]
ExecStart=%s os agent serve --listen 127.0.0.1:9977
Restart=on-failure
User=root
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
`, executable)
			if !apply {
				fmt.Fprint(a.out, unit)
				return nil
			}
			if err := a.confirm("install esctl-agent systemd unit"); err != nil {
				return err
			}
			path := unitDir + "/esctl-agent.service"
			if err := os.WriteFile(path, []byte(unit), 0o644); err != nil {
				return es.Configf("cannot write %q: %v", path, err)
			}
			a.info("unit written to " + path + ", run: systemctl daemon-reload && systemctl enable --now esctl-agent")
			return nil
		},
	}
	installCmd.Flags().StringVar(&binary, "binary", "", "path to the esctl binary")
	installCmd.Flags().StringVar(&unitDir, "unit-dir", "/etc/systemd/system", "systemd unit directory")
	installCmd.Flags().BoolVar(&apply, "apply", false, "write the unit file")
	cmd.AddCommand(installCmd)

	var collectURL string
	collectCmd := &cobra.Command{
		Use:   "collect",
		Short: "Collect a snapshot from an agent",
		RunE: func(cmd *cobra.Command, args []string) error {
			source := &agentSource{url: collectURL, client: &http.Client{Timeout: a.timeout}}
			snapshot, err := source.Snapshot(nil)
			if err != nil {
				return err
			}
			results := []hostSnapshot{{
				Label: collectURL, Snapshot: snapshot,
				Issues: oscollect.EvaluateSnapshot(snapshot, a.osThresholds()),
			}}
			return a.emitSnapshots(results)
		},
	}
	collectCmd.Flags().StringVar(&collectURL, "url", "http://127.0.0.1:9977", "agent url")
	cmd.AddCommand(collectCmd)
	return cmd
}
