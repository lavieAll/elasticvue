package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"gopkg.in/yaml.v3"
)

const SchemaVersion = 1

type Auth struct {
	Type         string `yaml:"type" json:"type"`
	Username     string `yaml:"username,omitempty" json:"username,omitempty"`
	Password     string `yaml:"password,omitempty" json:"-"`
	APIKey       string `yaml:"api_key,omitempty" json:"-"`
	AccessKey    string `yaml:"access_key,omitempty" json:"access_key,omitempty"`
	SecretKey    string `yaml:"secret_key,omitempty" json:"-"`
	SessionToken string `yaml:"session_token,omitempty" json:"-"`
	Region       string `yaml:"region,omitempty" json:"region,omitempty"`
	Service      string `yaml:"service,omitempty" json:"service,omitempty"`
}

type TLS struct {
	CA         string `yaml:"ca,omitempty" json:"ca,omitempty"`
	ClientCert string `yaml:"client_cert,omitempty" json:"client_cert,omitempty"`
	ClientKey  string `yaml:"client_key,omitempty" json:"-"`
	Insecure   bool   `yaml:"insecure,omitempty" json:"insecure,omitempty"`
	MinVersion string `yaml:"min_version,omitempty" json:"min_version,omitempty"`
	ServerName string `yaml:"server_name,omitempty" json:"server_name,omitempty"`
}

type SSHTunnel struct {
	Host     string `yaml:"host" json:"host"`
	Port     int    `yaml:"port,omitempty" json:"port,omitempty"`
	Remote   string `yaml:"remote" json:"remote"`
	Local    string `yaml:"local,omitempty" json:"local,omitempty"`
	Identity string `yaml:"identity,omitempty" json:"identity,omitempty"`
}

type Cluster struct {
	Name      string     `yaml:"name" json:"name"`
	URI       string     `yaml:"uri" json:"uri"`
	Auth      Auth       `yaml:"auth,omitempty" json:"auth"`
	TLS       TLS        `yaml:"tls,omitempty" json:"tls"`
	Proxy     string     `yaml:"proxy,omitempty" json:"proxy,omitempty"`
	SSHTunnel *SSHTunnel `yaml:"ssh_tunnel,omitempty" json:"ssh_tunnel,omitempty"`
	Timeout   string     `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

type OSTarget struct {
	Name       string `yaml:"name" json:"name"`
	SSH        string `yaml:"ssh,omitempty" json:"ssh,omitempty"`
	Identity   string `yaml:"identity,omitempty" json:"identity,omitempty"`
	Jump       string `yaml:"jump,omitempty" json:"jump,omitempty"`
	KnownHosts string `yaml:"known_hosts,omitempty" json:"known_hosts,omitempty"`
	URL        string `yaml:"url,omitempty" json:"url,omitempty"`
}

type Thresholds struct {
	CPUWarn      float64 `yaml:"cpu_warn" json:"cpu_warn"`
	CPUCrit      float64 `yaml:"cpu_crit" json:"cpu_crit"`
	MemAvailWarn float64 `yaml:"mem_avail_warn" json:"mem_avail_warn"`
	MemAvailCrit float64 `yaml:"mem_avail_crit" json:"mem_avail_crit"`
	DiskWarn     float64 `yaml:"disk_warn" json:"disk_warn"`
	DiskCrit     float64 `yaml:"disk_crit" json:"disk_crit"`
	IOWarn       float64 `yaml:"io_warn" json:"io_warn"`
	IOCrit       float64 `yaml:"io_crit" json:"io_crit"`
}

type Defaults struct {
	Output                  string `yaml:"output" json:"output"`
	Timeout                 string `yaml:"timeout" json:"timeout"`
	MaxRetries              int    `yaml:"max_retries" json:"max_retries"`
	NoColor                 bool   `yaml:"no_color" json:"no_color"`
	HideIndicesRegex        string `yaml:"hide_indices_regex" json:"hide_indices_regex"`
	HideNodeAttributesRegex string `yaml:"hide_node_attributes_regex" json:"hide_node_attributes_regex"`
	DocumentFieldMaxLength  int    `yaml:"document_field_max_length" json:"document_field_max_length"`
	LocalizeTimestamps      bool   `yaml:"localize_timestamps" json:"localize_timestamps"`
	PageSize                int    `yaml:"page_size" json:"page_size"`
	Confirm                 bool   `yaml:"confirm" json:"confirm"`
	Audit                   bool   `yaml:"audit" json:"audit"`
}

type Config struct {
	SchemaVersion int        `yaml:"schema_version" json:"schema_version"`
	Current       string     `yaml:"current,omitempty" json:"current,omitempty"`
	Defaults      Defaults   `yaml:"defaults" json:"defaults"`
	Clusters      []Cluster  `yaml:"clusters" json:"clusters"`
	OSTargets     []OSTarget `yaml:"os_targets,omitempty" json:"os_targets,omitempty"`
	Thresholds    Thresholds `yaml:"thresholds" json:"thresholds"`
}

type Paths struct {
	ConfigFile string
	ConfigDir  string
	StateDir   string
	CacheDir   string
}

func ResolvePaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, es.Configf("cannot determine home directory: %v", err)
	}
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	stateHome := os.Getenv("XDG_STATE_HOME")
	if stateHome == "" {
		stateHome = filepath.Join(home, ".local", "state")
	}
	cacheHome := os.Getenv("XDG_CACHE_HOME")
	if cacheHome == "" {
		cacheHome = filepath.Join(home, ".cache")
	}
	configDir := filepath.Join(configHome, "esctl")
	return Paths{
		ConfigFile: filepath.Join(configDir, "config.yaml"),
		ConfigDir:  configDir,
		StateDir:   filepath.Join(stateHome, "esctl"),
		CacheDir:   filepath.Join(cacheHome, "esctl"),
	}, nil
}

func Default() Config {
	return Config{
		SchemaVersion: SchemaVersion,
		Defaults: Defaults{
			Output:                  "table",
			Timeout:                 "30s",
			MaxRetries:              2,
			NoColor:                 false,
			HideIndicesRegex:        `^\..*`,
			HideNodeAttributesRegex: `^(ml|xpack|transform)\.`,
			DocumentFieldMaxLength:  200,
			LocalizeTimestamps:      true,
			PageSize:                20,
			Confirm:                 true,
			Audit:                   false,
		},
		Thresholds: Thresholds{
			CPUWarn:      70,
			CPUCrit:      85,
			MemAvailWarn: 15,
			MemAvailCrit: 8,
			DiskWarn:     85,
			DiskCrit:     90,
			IOWarn:       80,
			IOCrit:       95,
		},
	}
}

var envPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

func ExpandEnv(input string) string {
	return envPattern.ReplaceAllStringFunc(input, func(match string) string {
		name := envPattern.FindStringSubmatch(match)[1]
		return os.Getenv(name)
	})
}

func Load(path string) (Config, Paths, error) {
	paths, err := ResolvePaths()
	if err != nil {
		return Config{}, Paths{}, err
	}
	if path != "" {
		paths.ConfigFile = path
		paths.ConfigDir = filepath.Dir(path)
	}
	cfg := Default()
	data, readErr := os.ReadFile(paths.ConfigFile)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return cfg, paths, nil
		}
		return Config{}, paths, es.Configf("cannot read config %q: %v", paths.ConfigFile, readErr)
	}
	if err := checkFilePermissions(paths.ConfigFile); err != nil {
		return Config{}, paths, err
	}
	expanded := ExpandEnv(string(data))
	loaded := Default()
	if err := yaml.Unmarshal([]byte(expanded), &loaded); err != nil {
		return Config{}, paths, es.Configf("cannot parse config %q: %v", paths.ConfigFile, err)
	}
	cfg = mergeDefaults(loaded)
	if err := migrate(&cfg); err != nil {
		return Config{}, paths, err
	}
	return cfg, paths, nil
}

func mergeDefaults(loaded Config) Config {
	base := Default()
	if loaded.SchemaVersion == 0 {
		loaded.SchemaVersion = base.SchemaVersion
	}
	if loaded.Defaults.Output == "" {
		loaded.Defaults.Output = base.Defaults.Output
	}
	if loaded.Defaults.Timeout == "" {
		loaded.Defaults.Timeout = base.Defaults.Timeout
	}
	if loaded.Defaults.MaxRetries == 0 {
		loaded.Defaults.MaxRetries = base.Defaults.MaxRetries
	}
	if loaded.Defaults.HideIndicesRegex == "" {
		loaded.Defaults.HideIndicesRegex = base.Defaults.HideIndicesRegex
	}
	if loaded.Defaults.HideNodeAttributesRegex == "" {
		loaded.Defaults.HideNodeAttributesRegex = base.Defaults.HideNodeAttributesRegex
	}
	if loaded.Defaults.DocumentFieldMaxLength == 0 {
		loaded.Defaults.DocumentFieldMaxLength = base.Defaults.DocumentFieldMaxLength
	}
	if loaded.Defaults.PageSize == 0 {
		loaded.Defaults.PageSize = base.Defaults.PageSize
	}
	if loaded.Thresholds.CPUWarn == 0 {
		loaded.Thresholds.CPUWarn = base.Thresholds.CPUWarn
	}
	if loaded.Thresholds.CPUCrit == 0 {
		loaded.Thresholds.CPUCrit = base.Thresholds.CPUCrit
	}
	if loaded.Thresholds.MemAvailWarn == 0 {
		loaded.Thresholds.MemAvailWarn = base.Thresholds.MemAvailWarn
	}
	if loaded.Thresholds.MemAvailCrit == 0 {
		loaded.Thresholds.MemAvailCrit = base.Thresholds.MemAvailCrit
	}
	if loaded.Thresholds.DiskWarn == 0 {
		loaded.Thresholds.DiskWarn = base.Thresholds.DiskWarn
	}
	if loaded.Thresholds.DiskCrit == 0 {
		loaded.Thresholds.DiskCrit = base.Thresholds.DiskCrit
	}
	if loaded.Thresholds.IOWarn == 0 {
		loaded.Thresholds.IOWarn = base.Thresholds.IOWarn
	}
	if loaded.Thresholds.IOCrit == 0 {
		loaded.Thresholds.IOCrit = base.Thresholds.IOCrit
	}
	return loaded
}

func checkFilePermissions(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if info.Mode().Perm()&0o077 != 0 {
		return es.Configf("config %q is readable by other users (mode %o), run: chmod 600 %s", path, info.Mode().Perm(), path)
	}
	return nil
}

func EnsureDir(path string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return es.Configf("cannot create directory %q: %v", path, err)
	}
	return nil
}

func (c *Config) Save(path string) error {
	paths, err := ResolvePaths()
	if err != nil {
		return err
	}
	if path == "" {
		path = paths.ConfigFile
	}
	if err := EnsureDir(filepath.Dir(path)); err != nil {
		return err
	}
	c.SchemaVersion = SchemaVersion
	data, err := yaml.Marshal(c)
	if err != nil {
		return es.Configf("cannot encode config: %v", err)
	}
	return WriteFileAtomic(path, data, 0o600)
}

func WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := EnsureDir(dir); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".esctl-*")
	if err != nil {
		return es.Configf("cannot create temporary file in %q: %v", dir, err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return es.Configf("cannot set permissions on %q: %v", tempName, err)
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return es.Configf("cannot write %q: %v", tempName, err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return es.Configf("cannot sync %q: %v", tempName, err)
	}
	if err := temp.Close(); err != nil {
		return es.Configf("cannot close %q: %v", tempName, err)
	}
	if err := os.Rename(tempName, path); err != nil {
		return es.Configf("cannot replace %q: %v", path, err)
	}
	return nil
}

func (c *Config) Cluster(name string) (*Cluster, error) {
	target := name
	if target == "" {
		target = c.Current
	}
	if target == "" && len(c.Clusters) == 1 {
		return &c.Clusters[0], nil
	}
	if target == "" {
		return nil, es.Configf("no cluster selected, run: esctl config cluster use <name>")
	}
	for index := range c.Clusters {
		if c.Clusters[index].Name == target {
			return &c.Clusters[index], nil
		}
	}
	return nil, es.Configf("cluster %q is not configured, run: esctl config cluster list", target)
}

func (c *Config) ClusterNames() []string {
	names := make([]string, 0, len(c.Clusters))
	for _, cluster := range c.Clusters {
		names = append(names, cluster.Name)
	}
	sort.Strings(names)
	return names
}

func (c *Config) HasCluster(name string) bool {
	for _, cluster := range c.Clusters {
		if cluster.Name == name {
			return true
		}
	}
	return false
}

func (c *Config) AddCluster(cluster Cluster, overwrite bool) error {
	if strings.TrimSpace(cluster.Name) == "" {
		return es.Usagef("cluster name is required")
	}
	if strings.TrimSpace(cluster.URI) == "" {
		return es.Usagef("cluster uri is required")
	}
	for index := range c.Clusters {
		if c.Clusters[index].Name == cluster.Name {
			if !overwrite {
				return es.Configf("cluster %q already exists, use --overwrite to replace it", cluster.Name)
			}
			c.Clusters[index] = cluster
			return nil
		}
	}
	c.Clusters = append(c.Clusters, cluster)
	if c.Current == "" {
		c.Current = cluster.Name
	}
	return nil
}

func (c *Config) RemoveCluster(name string) error {
	for index := range c.Clusters {
		if c.Clusters[index].Name != name {
			continue
		}
		c.Clusters = append(c.Clusters[:index], c.Clusters[index+1:]...)
		if c.Current == name {
			c.Current = ""
			if len(c.Clusters) > 0 {
				c.Current = c.Clusters[0].Name
			}
		}
		return nil
	}
	return es.NotFoundf(fmt.Sprintf("cluster %q does not exist", name))
}

func (c *Config) SetCurrent(name string) error {
	if !c.HasCluster(name) {
		return es.NotFoundf(fmt.Sprintf("cluster %q does not exist", name))
	}
	c.Current = name
	return nil
}

func (c *Cluster) TimeoutDuration() time.Duration {
	if c.Timeout == "" {
		return 0
	}
	d, err := time.ParseDuration(c.Timeout)
	if err != nil {
		return 0
	}
	return d
}

func (c *Cluster) ToESOptions() es.Options {
	timeout := c.TimeoutDuration()
	return es.Options{
		URI:     c.URI,
		Auth:    es.Auth(c.Auth),
		TLS:     es.TLSOptions(c.TLS),
		Proxy:   c.Proxy,
		Timeout: timeout,
	}
}
