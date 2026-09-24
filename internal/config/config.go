package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the top-level gateway configuration loaded from YAML.
type Config struct {
	Server    ServerConfig    `yaml:"server"`
	Admin     AdminConfig     `yaml:"admin"`
	Redis     RedisConfig     `yaml:"redis"`
	Logging   LoggingConfig   `yaml:"logging"`
	Plugins   []PluginConfig  `yaml:"plugins"` // global plugins
	Upstreams []UpstreamConfig `yaml:"upstreams"`
	Routes    []RouteConfig   `yaml:"routes"`
}

type ServerConfig struct {
	Listen              string        `yaml:"listen"`
	TLSCertFile         string        `yaml:"tls_cert_file"`
	TLSKeyFile          string        `yaml:"tls_key_file"`
	EnableH2C           bool          `yaml:"enable_h2c"`
	ReadHeaderTimeout   Duration      `yaml:"read_header_timeout"`
	IdleTimeout         Duration      `yaml:"idle_timeout"`
	ShutdownTimeout     Duration      `yaml:"shutdown_timeout"`
	DrainDelay          Duration      `yaml:"drain_delay"`
	MaxHeaderBytes      int           `yaml:"max_header_bytes"`
	MaxConcurrent       int           `yaml:"max_concurrent"`
	AccessLogBuffer     int           `yaml:"access_log_buffer"`
}

type AdminConfig struct {
	Listen string `yaml:"listen"`
}

type RedisConfig struct {
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
	Enabled  bool   `yaml:"enabled"`
}

type LoggingConfig struct {
	Level  string `yaml:"level"`  // debug, info, warn, error
	Format string `yaml:"format"` // json, text
}

type UpstreamConfig struct {
	Name     string          `yaml:"name"`
	Strategy string          `yaml:"strategy"` // round_robin, weighted, least_conn
	Backends []BackendConfig `yaml:"backends"`
	Health   HealthConfig    `yaml:"health"`
	Proxy    ProxyConfig     `yaml:"proxy"`
}

type BackendConfig struct {
	URL    string `yaml:"url"`
	Weight int    `yaml:"weight"`
}

type HealthConfig struct {
	Path             string   `yaml:"path"`
	Interval         Duration `yaml:"interval"`
	Timeout          Duration `yaml:"timeout"`
	HealthyThreshold int      `yaml:"healthy_threshold"`
	UnhealthyThreshold int    `yaml:"unhealthy_threshold"`
	PassiveEjectAfter  int    `yaml:"passive_eject_after"`
	PassiveEjectFor    Duration `yaml:"passive_eject_for"`
}

type ProxyConfig struct {
	Timeout            Duration `yaml:"timeout"`
	MaxIdleConnsPerHost int     `yaml:"max_idle_conns_per_host"`
	IdleConnTimeout    Duration `yaml:"idle_conn_timeout"`
	ForceHTTP2         bool     `yaml:"force_http2"`
	H2C                bool     `yaml:"h2c"`
	Retries            int      `yaml:"retries"`
}

type RouteConfig struct {
	Name     string         `yaml:"name"`
	Priority int            `yaml:"priority"`
	Match    MatchConfig    `yaml:"match"`
	Upstream string         `yaml:"upstream"`
	Plugins  []PluginConfig `yaml:"plugins"`
	StripPrefix string      `yaml:"strip_prefix"`
}

type MatchConfig struct {
	Path    string            `yaml:"path"`    // exact, prefix (ends with /*), or {param}
	Methods []string          `yaml:"methods"`
	Headers map[string]string `yaml:"headers"` // value or /regex/
	Query   map[string]string `yaml:"query"`
}

type PluginConfig struct {
	Name   string    `yaml:"name"`
	Config yaml.Node `yaml:"config"`
}

// Duration wraps time.Duration for YAML unmarshaling.
type Duration time.Duration

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) Duration() time.Duration { return time.Duration(d) }

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return Parse(data)
}

func Parse(data []byte) (*Config, error) {
	cfg := Default()
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Listen:            ":8080",
			ReadHeaderTimeout: Duration(5 * time.Second),
			IdleTimeout:       Duration(60 * time.Second),
			ShutdownTimeout:   Duration(30 * time.Second),
			DrainDelay:        Duration(5 * time.Second),
			MaxHeaderBytes:    1 << 20,
			AccessLogBuffer:   4096,
		},
		Admin: AdminConfig{
			Listen: ":9090",
		},
		Logging: LoggingConfig{
			Level:  "info",
			Format: "json",
		},
	}
}
