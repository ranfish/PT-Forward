package model

type ServerConfig struct {
	Host        string   `yaml:"host"         mapstructure:"host"`
	Port        int      `yaml:"port"         mapstructure:"port"`
	Mode        string   `yaml:"mode"         mapstructure:"mode"`
	CORSOrigins []string `yaml:"cors_origins" mapstructure:"cors_origins"`
	APIToken    string   `yaml:"api_token"    mapstructure:"api_token"`
	TLSEnabled  bool     `yaml:"tls_enabled"  mapstructure:"tls_enabled"`
	TLSCert     string   `yaml:"tls_cert"     mapstructure:"tls_cert"`
	TLSKey      string   `yaml:"tls_key"      mapstructure:"tls_key"`
}

type DatabaseConfig struct {
	Driver       string `yaml:"driver"          mapstructure:"driver"`
	SQLitePath   string `yaml:"sqlite_path"     mapstructure:"sqlite_path"`
	MySQLDSN     string `yaml:"mysql_dsn"       mapstructure:"mysql_dsn"`
	MaxOpenConns int    `yaml:"max_open_conns"  mapstructure:"max_open_conns"`
	MaxIdleConns int    `yaml:"max_idle_conns"  mapstructure:"max_idle_conns"`
	LogLevel     string `yaml:"log_level"       mapstructure:"log_level"`
	// BusyTimeout §59.832 刀B：SQLite busy_timeout 毫秒（默认 15000——
	// 原 DSN 硬编码 5000 升三倍：锁竞争下「报错丢失→排队等待」）。
	BusyTimeout int `yaml:"busy_timeout" mapstructure:"busy_timeout"`
}

type LogConfig struct {
	Directory  string `yaml:"directory"    mapstructure:"directory"`
	Level      string `yaml:"level"        mapstructure:"level"`
	MaxAgeDays int    `yaml:"max_age_days" mapstructure:"max_age_days"`
	// Compress §59.864: 指针化——bool 零值歧义（显式 false 须可表达）。
	// nil=未设→loader 兜底 true（99 型极简 config 自动获得 10× 压缩）。
	Compress *bool `yaml:"compress"      mapstructure:"compress"`
	Format   string `yaml:"format"       mapstructure:"format"`
}

type SecurityConfig struct {
	EncryptionKey  string   `yaml:"encryption_key"       mapstructure:"encryption_key"`
	TrustedProxies []string `yaml:"trusted_proxies"      mapstructure:"trusted_proxies"`
}

type MemoryConfig struct {
	MaxTotalMB  int     `yaml:"max_total_mb"  mapstructure:"max_total_mb"`
	WarnPercent float64 `yaml:"warn_percent"  mapstructure:"warn_percent"`
}
