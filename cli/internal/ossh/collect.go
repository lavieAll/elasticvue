package ossh

import (
	"context"
	"fmt"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/oscollect"
)

var remoteFiles = []string{
	"stat",
	"meminfo",
	"loadavg",
	"uptime",
	"version",
	"cpuinfo",
	"vmstat",
	"diskstats",
	"mounts",
	"net/dev",
	"net/snmp",
	"net/sockstat",
	"sys/fs/file-nr",
	"sys/kernel/hostname",
	"pressure/cpu",
	"pressure/memory",
	"pressure/io",
}

const statfsLoop = `while read dev mnt fstype rest; do
  case "$fstype" in
    ext2|ext3|ext4|xfs|btrfs|zfs|nfs|nfs4|overlay)
      printf '@@@statfs:%s\n' "$mnt"
      stat -f -c '%S %b %a %c %d' "$mnt" 2>/dev/null
      printf '\n'
      ;;
  esac
done < /proc/mounts
`

func BuildScript() string {
	var builder strings.Builder
	for _, name := range remoteFiles {
		fmt.Fprintf(&builder, "printf '@@@proc/%s\\n'\n", name)
		fmt.Fprintf(&builder, "cat /proc/%s 2>/dev/null\n", name)
		builder.WriteString("printf '\\n'\n")
	}
	builder.WriteString("printf '@@@etc/os-release\\n'\n")
	builder.WriteString("cat /etc/os-release 2>/dev/null\n")
	builder.WriteString("printf '\\n'\n")
	builder.WriteString(statfsLoop)
	return builder.String()
}

func ParseFiles(output []byte) map[string][]byte {
	files := map[string][]byte{}
	var current string
	var buffer strings.Builder

	flush := func() {
		if current == "" {
			return
		}
		files[current] = []byte(strings.TrimPrefix(buffer.String(), "\n"))
		buffer.Reset()
	}

	for _, line := range strings.Split(string(output), "\n") {
		if strings.HasPrefix(line, "@@@") {
			flush()
			current = strings.TrimSpace(strings.TrimPrefix(line, "@@@"))
			continue
		}
		if current == "" {
			continue
		}
		buffer.WriteString(line)
		buffer.WriteString("\n")
	}
	flush()
	return files
}

func (c *Client) Collect(ctx context.Context) (map[string][]byte, error) {
	output, err := c.Run(ctx, BuildScript())
	if err != nil {
		return nil, err
	}
	files := ParseFiles(output)
	if len(files) == 0 {
		return nil, fmt.Errorf("remote collection on %s returned no data", c.target.label())
	}
	return files, nil
}

func (c *Client) Snapshot(ctx context.Context, previous *oscollect.Snapshot) (*oscollect.Snapshot, error) {
	files, err := c.Collect(ctx)
	if err != nil {
		return nil, err
	}
	collector := oscollect.NewCollector("/")
	collector.Files = files
	collector.IncludeProcesses(false)
	snapshot, err := collector.CollectFromFiles(previous)
	if err != nil {
		return nil, err
	}
	return snapshot, nil
}
