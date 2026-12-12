package config

type Config struct {
	Sources []SourceConfig `toml:"sources" jsonschema:"required,minItems=1"`
	Outputs []OutputConfig `toml:"outputs" jsonschema:"required,minItems=1"`
	State   StateConfig    `toml:"state" jsonschema:"required"`
	Logging LoggingConfig  `toml:"logging" jsonschema:"required"`
	Runtime RuntimeConfig  `toml:"runtime"`
	Retry   RetryConfig    `toml:"retry" jsonschema:"required"`
}

type SourceConfig struct {
	Type                   string   `toml:"type" jsonschema:"required,enum=docker"`
	Name                   string   `toml:"name" jsonschema:"required"`
	Endpoint               string   `toml:"endpoint" jsonschema:"required"`
	HostIP                 string   `toml:"host_ip"`
	BaseDomain             string   `toml:"base_domain"`
	ExcludeComposeProjects []string `toml:"exclude_compose_projects"`
	IncludeComposeFiles    []string `toml:"include_compose_files"`
	ExcludeComposeFiles    []string `toml:"exclude_compose_files"`
}

type OutputConfig struct {
	Type        string        `toml:"type" jsonschema:"required,enum=adguard,enum=cloudflare,enum=pihole,enum=technitium,enum=telltaledns"`
	Name        string        `toml:"name" jsonschema:"required"`
	Enabled     *bool         `toml:"enabled"`
	URL         string        `toml:"url"`
	Username    string        `toml:"username"`
	Password    string        `toml:"password"`
	PasswordRef string        `toml:"password_ref"`
	ZoneID      string        `toml:"zone_id"`
	Zone        string        `toml:"zone"`
	APIKey      string        `toml:"api_key"`
	APIKeyRef   string        `toml:"api_key_ref"`
	APIToken    string        `toml:"api_token"`
	APITokenRef string        `toml:"api_token_ref"`
	Tunnel      *TunnelConfig `toml:"tunnel"`
}

func (c OutputConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

type TunnelConfig struct {
	AccountID string `toml:"account_id" jsonschema:"required"`
	Name      string `toml:"name" jsonschema:"required"`
	Source    string `toml:"source" jsonschema:"required"`
}

func (c *TunnelConfig) IsEnabled() bool {
	return c != nil
}

type StateConfig struct {
	Path string `toml:"path" jsonschema:"required"`
}

type LoggingConfig struct {
	Level      string `toml:"level" jsonschema:"required,enum=trace,enum=debug,enum=info,enum=warn,enum=error"`
	Format     string `toml:"format" jsonschema:"required,enum=json,enum=text"`
	MaxSizeMB  int    `toml:"max_size_mb"`
	MaxBackups int    `toml:"max_backups"`
}

type RuntimeConfig struct {
	OperationTimeout   string `toml:"operation_timeout"`
	RemovalGracePeriod string `toml:"removal_grace_period"`
}

type RetryConfig struct {
	InitialInterval string `toml:"initial_interval" jsonschema:"required"`
	MaxInterval     string `toml:"max_interval" jsonschema:"required"`
	MaxElapsedTime  string `toml:"max_elapsed_time" jsonschema:"required"`
}
