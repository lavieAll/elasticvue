package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandEnv(t *testing.T) {
	t.Setenv("ESCTL_TEST_USER", "elastic")
	input := "username: ${ESCTL_TEST_USER}\nmissing: ${ESCTL_NOT_SET}"
	expected := "username: elastic\nmissing: "
	if actual := ExpandEnv(input); actual != expected {
		t.Fatalf("unexpected expansion %q", actual)
	}
}

func TestLoadExpandsEnvAndChecksPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := "schema_version: 1\nclusters:\n  - name: local\n    uri: http://localhost:9200\n    auth:\n      type: basic\n      username: ${ESCTL_TEST_USER}\n      password: secret\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ESCTL_TEST_USER", "elastic")
	cfg, _, err := Load(path)
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	cluster, err := cfg.Cluster("local")
	if err != nil {
		t.Fatal(err)
	}
	if cluster.Auth.Username != "elastic" {
		t.Fatalf("env var was not expanded: %q", cluster.Auth.Username)
	}
	if cluster.TLS.MinVersion != "1.2" {
		t.Fatalf("migration must set a tls min version, got %q", cluster.TLS.MinVersion)
	}

	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(path); err == nil {
		t.Fatal("world readable config must be rejected")
	}
}

func TestSaveLoadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg := Default()
	if err := cfg.AddCluster(Cluster{Name: "a", URI: "http://localhost:9200", Auth: Auth{Type: "none"}}, false); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600, got %o", info.Mode().Perm())
	}
	loaded, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Clusters) != 1 || loaded.Current != "a" {
		t.Fatalf("unexpected config %+v", loaded)
	}
}

func TestAddClusterDuplicate(t *testing.T) {
	cfg := Default()
	cluster := Cluster{Name: "a", URI: "http://localhost:9200"}
	if err := cfg.AddCluster(cluster, false); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddCluster(cluster, false); err == nil {
		t.Fatal("duplicate cluster must fail without overwrite")
	}
	cluster.URI = "http://other:9200"
	if err := cfg.AddCluster(cluster, true); err != nil {
		t.Fatal(err)
	}
	if cfg.Clusters[0].URI != "http://other:9200" {
		t.Fatal("overwrite did not replace the cluster")
	}
}

func TestImportPredefined(t *testing.T) {
	cfg := Default()
	data := []byte(`[
	  {"name": "prod", "uri": "https://es.example.com:9200", "username": "elastic", "password": "secret"},
	  {"name": "session", "uri": "https://secure.example.com:9200", "username": "elastic", "password": "secret", "secretStorage": "session"},
	  {"name": "s3", "uri": "https://aws.example.com", "S3accessKeyId": "AKIA", "S3secretAccessKey": "KEY", "S3region": "eu-west-1"}
	]`)
	report, err := ImportPredefinedData(&cfg, data, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Imported) != 3 {
		t.Fatalf("unexpected report %+v", report)
	}
	if len(report.Warnings) != 1 {
		t.Fatalf("session secrets must produce a warning: %+v", report)
	}
	prod, _ := cfg.Cluster("prod")
	if prod.Auth.Type != "basic" || prod.Auth.Password != "secret" {
		t.Fatalf("unexpected auth %+v", prod.Auth)
	}
	session, _ := cfg.Cluster("session")
	if session.Auth.Password != "" {
		t.Fatal("session secrets must not be persisted")
	}
	s3, _ := cfg.Cluster("s3")
	if s3.Auth.Type != "aws_iam" || s3.Auth.Region != "eu-west-1" {
		t.Fatalf("unexpected aws auth %+v", s3.Auth)
	}

	report, err = ImportPredefinedData(&cfg, data, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 3 {
		t.Fatalf("expected duplicates to be skipped: %+v", report)
	}
}

func TestBackupRoundtrip(t *testing.T) {
	cfg := Default()
	cfg.AddCluster(Cluster{Name: "a", URI: "http://localhost:9200", Auth: Auth{Type: "basic", Username: "elastic", Password: "secret"}}, false)
	exported, err := cfg.ExportYAML(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(exported) == 0 {
		t.Fatal("empty export")
	}
	var raw string
	raw = string(exported)
	if index(raw, "secret") >= 0 {
		t.Fatal("export without secrets must not contain the password")
	}
	restored := Default()
	if _, err := restored.ImportBackup(exported, "yaml", true); err != nil {
		t.Fatal(err)
	}
	if len(restored.Clusters) != 1 || restored.Clusters[0].Name != "a" {
		t.Fatalf("unexpected restored config %+v", restored)
	}
}

func index(value, needle string) int {
	for i := 0; i+len(needle) <= len(value); i++ {
		if value[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}

func TestMigrateNewerSchema(t *testing.T) {
	cfg := Default()
	cfg.SchemaVersion = SchemaVersion + 1
	if err := migrate(&cfg); err == nil {
		t.Fatal("newer schema must be rejected")
	}
}

func TestMigrateOldSchema(t *testing.T) {
	cfg := Config{Clusters: []Cluster{{Name: "a", URI: "http://localhost:9200", Auth: Auth{Username: "elastic", Password: "secret"}}}}
	if err := migrate(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Clusters[0].Auth.Type != "basic" {
		t.Fatalf("expected auth type to be inferred, got %q", cfg.Clusters[0].Auth.Type)
	}
	if cfg.SchemaVersion != SchemaVersion {
		t.Fatal("schema version was not upgraded")
	}
}
