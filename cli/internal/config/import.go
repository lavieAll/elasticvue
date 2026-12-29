package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/es"
)

type predefinedCluster struct {
	Name              string `json:"name"`
	URI               string `json:"uri"`
	Username          string `json:"username"`
	Password          string `json:"password"`
	APIKey            string `json:"apiKey"`
	SecretStorage     string `json:"secretStorage"`
	S3AccessKeyID     string `json:"S3accessKeyId"`
	S3SecretAccessKey string `json:"S3secretAccessKey"`
	S3Region          string `json:"S3region"`
	S3SessionToken    string `json:"S3sessionToken"`
}

type ImportReport struct {
	Imported []string `json:"imported"`
	Skipped  []string `json:"skipped"`
	Warnings []string `json:"warnings"`
}

type ImportOptions struct {
	Overwrite     bool
	Current       string
	DefaultPrefix string
}

func ImportPredefined(cfg *Config, path string, opts ImportOptions) (ImportReport, error) {
	report := ImportReport{Imported: []string{}, Skipped: []string{}, Warnings: []string{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return report, es.Configf("cannot read %q: %v", path, err)
	}
	return ImportPredefinedData(cfg, data, opts)
}

func ImportPredefinedData(cfg *Config, data []byte, opts ImportOptions) (ImportReport, error) {
	report := ImportReport{Imported: []string{}, Skipped: []string{}, Warnings: []string{}}
	var entries []predefinedCluster
	if err := json.Unmarshal(data, &entries); err != nil {
		var wrapper struct {
			Clusters []predefinedCluster `json:"clusters"`
		}
		if wrapperErr := json.Unmarshal(data, &wrapper); wrapperErr != nil || len(wrapper.Clusters) == 0 {
			return report, es.Configf("cannot parse predefined clusters: %v", err)
		}
		entries = wrapper.Clusters
	}
	for _, entry := range entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			name = strings.TrimSpace(entry.URI)
		}
		if opts.DefaultPrefix != "" {
			name = opts.DefaultPrefix + name
		}
		if strings.TrimSpace(entry.URI) == "" {
			report.Skipped = append(report.Skipped, fmt.Sprintf("%s (missing uri)", name))
			continue
		}
		cluster := Cluster{Name: name, URI: entry.URI}
		switch {
		case entry.S3AccessKeyID != "":
			cluster.Auth = Auth{
				Type:      "aws_iam",
				AccessKey: entry.S3AccessKeyID,
				SecretKey: entry.S3SecretAccessKey,
				Region:    entry.S3Region,
				Service:   "es",
			}
		case entry.APIKey != "":
			cluster.Auth = Auth{Type: "api_key", APIKey: entry.APIKey}
		case entry.Username != "":
			cluster.Auth = Auth{Type: "basic", Username: entry.Username, Password: entry.Password}
		default:
			cluster.Auth = Auth{Type: "none"}
		}
		if entry.SecretStorage == "session" {
			cluster.Auth.Password = ""
			cluster.Auth.APIKey = ""
			cluster.Auth.SecretKey = ""
			cluster.Auth.SessionToken = ""
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"%s uses secretStorage=session, set ESCTL_PASSWORD or ESCTL_API_KEY before connecting", name))
		}
		if cfg.HasCluster(name) && !opts.Overwrite {
			report.Skipped = append(report.Skipped, fmt.Sprintf("%s (already exists)", name))
			continue
		}
		if err := cfg.AddCluster(cluster, opts.Overwrite); err != nil {
			return report, err
		}
		report.Imported = append(report.Imported, name)
	}
	if opts.Current != "" {
		if err := cfg.SetCurrent(opts.Current); err != nil {
			return report, err
		}
	}
	return report, nil
}
