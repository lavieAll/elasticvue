package config

import (
	"github.com/lavieAll/elasticvue/cli/internal/es"
)

func migrate(cfg *Config) error {
	if cfg.SchemaVersion > SchemaVersion {
		return es.Configf("config schema_version %d is newer than supported %d, upgrade esctl", cfg.SchemaVersion, SchemaVersion)
	}
	for cfg.SchemaVersion < SchemaVersion {
		switch cfg.SchemaVersion {
		case 0:
			for index := range cfg.Clusters {
				cluster := &cfg.Clusters[index]
				if cluster.Auth.Type == "" {
					if cluster.Auth.APIKey != "" {
						cluster.Auth.Type = "api_key"
					} else if cluster.Auth.Username != "" || cluster.Auth.Password != "" {
						cluster.Auth.Type = "basic"
					} else {
						cluster.Auth.Type = "none"
					}
				}
				if cluster.TLS.MinVersion == "" {
					cluster.TLS.MinVersion = "1.2"
				}
			}
			cfg.SchemaVersion = 1
		default:
			cfg.SchemaVersion = SchemaVersion
		}
	}
	for index := range cfg.Clusters {
		if cfg.Clusters[index].Auth.Type == "" {
			cfg.Clusters[index].Auth.Type = "none"
		}
		if cfg.Clusters[index].TLS.MinVersion == "" {
			cfg.Clusters[index].TLS.MinVersion = "1.2"
		}
	}
	return nil
}
