package config

import (
	"encoding/json"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"gopkg.in/yaml.v3"
)

type Backup struct {
	SchemaVersion int        `json:"schema_version" yaml:"schema_version"`
	Current       string     `json:"current,omitempty" yaml:"current,omitempty"`
	Defaults      Defaults   `json:"defaults" yaml:"defaults"`
	Clusters      []Cluster  `json:"clusters" yaml:"clusters"`
	OSTargets     []OSTarget `json:"os_targets,omitempty" yaml:"os_targets,omitempty"`
	Thresholds    Thresholds `json:"thresholds" yaml:"thresholds"`
}

func (c *Config) Backup(includeSecrets bool) Backup {
	backup := Backup{
		SchemaVersion: c.SchemaVersion,
		Current:       c.Current,
		Defaults:      c.Defaults,
		Clusters:      make([]Cluster, len(c.Clusters)),
		OSTargets:     c.OSTargets,
		Thresholds:    c.Thresholds,
	}
	for index, cluster := range c.Clusters {
		copied := cluster
		if !includeSecrets {
			copied.Auth.Password = ""
			copied.Auth.APIKey = ""
			copied.Auth.SecretKey = ""
			copied.Auth.SessionToken = ""
		}
		backup.Clusters[index] = copied
	}
	return backup
}

func (c *Config) ExportYAML(includeSecrets bool) ([]byte, error) {
	data, err := yaml.Marshal(c.Backup(includeSecrets))
	if err != nil {
		return nil, es.Configf("cannot encode backup: %v", err)
	}
	return data, nil
}

func (c *Config) ExportJSON(includeSecrets bool) ([]byte, error) {
	data, err := json.MarshalIndent(c.Backup(includeSecrets), "", "  ")
	if err != nil {
		return nil, es.Configf("cannot encode backup: %v", err)
	}
	return append(data, '\n'), nil
}

func (c *Config) ImportBackup(data []byte, format string, overwrite bool) (ImportReport, error) {
	report := ImportReport{Imported: []string{}, Skipped: []string{}, Warnings: []string{}}
	backup := Backup{}
	var err error
	if format == "json" {
		err = json.Unmarshal(data, &backup)
	} else {
		err = yaml.Unmarshal(data, &backup)
	}
	if err != nil {
		return report, es.Configf("cannot parse backup: %v", err)
	}
	c.Defaults = backup.Defaults
	c.Thresholds = backup.Thresholds
	if len(backup.OSTargets) > 0 {
		c.OSTargets = backup.OSTargets
	}
	for _, cluster := range backup.Clusters {
		if c.HasCluster(cluster.Name) && !overwrite {
			report.Skipped = append(report.Skipped, cluster.Name+" (already exists)")
			continue
		}
		if err := c.AddCluster(cluster, overwrite); err != nil {
			return report, err
		}
		report.Imported = append(report.Imported, cluster.Name)
	}
	if backup.Current != "" && c.HasCluster(backup.Current) {
		c.Current = backup.Current
	}
	return report, nil
}
