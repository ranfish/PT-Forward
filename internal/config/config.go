package config

import (
	"fmt"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
)

type Config struct {
	Server   model.ServerConfig   `yaml:"server" mapstructure:"server"`
	Database model.DatabaseConfig `yaml:"database" mapstructure:"database"`
	Log      model.LogConfig      `yaml:"log" mapstructure:"log"`
	Security model.SecurityConfig `yaml:"security" mapstructure:"security"`
	Memory   model.MemoryConfig   `yaml:"memory" mapstructure:"memory"`
	Debug    DebugConfig          `yaml:"debug" mapstructure:"debug"`
}

// DebugConfig §59.279: 诊断基建开关（默认全关——生产按需开启）。
type DebugConfig struct {
	// Pprof: 容器内 localhost:6060 /debug/pprof（协程栈/dump——pt29 批量获取
	// 卡死案的盲诊代价：无 pprof 只能 wchan/strace 侧写。docker exec curl 即用）
	Pprof bool `yaml:"pprof" mapstructure:"pprof"`
}

func (c *Config) Validate() error {
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		return configError(ErrConfigValidate, fmt.Sprintf("server.port must be 1-65535, got %d", c.Server.Port), nil)
	}
	if c.Server.Mode != "debug" && c.Server.Mode != "release" {
		return configError(ErrConfigValidate, fmt.Sprintf("server.mode must be 'debug' or 'release', got %q", c.Server.Mode), nil)
	}
	if c.Database.Driver != "sqlite" && c.Database.Driver != "mysql" {
		return configError(ErrConfigValidate, fmt.Sprintf("database.driver must be 'sqlite' or 'mysql', got %q", c.Database.Driver), nil)
	}
	if c.Database.Driver == "mysql" && c.Database.MySQLDSN == "" {
		return configError(ErrConfigValidate, "database.mysql_dsn is required when driver is mysql", nil)
	}
	validLogLevels := map[string]bool{"debug": true, "info": true, "warn": true, "error": true}
	if !validLogLevels[strings.ToLower(c.Log.Level)] {
		return configError(ErrConfigValidate, fmt.Sprintf("log.level must be debug/info/warn/error, got %q", c.Log.Level), nil)
	}
	return nil
}

func DefaultConfig() *Config {
	compress := true // §59.864: Compress 指针化（显式 true）
	return &Config{
		Server: model.ServerConfig{
			Host:        "0.0.0.0",
			Port:        8765,
			Mode:        "release",
			CORSOrigins: []string{"*"},
		},
		Database: model.DatabaseConfig{
			Driver:       "sqlite",
			SQLitePath:   "./data/pt-forward.db",
			MaxOpenConns: 10,
			MaxIdleConns: 5,
			LogLevel:     "warn",
			BusyTimeout:  15000, // §59.832 刀B：锁竞争「报错丢失→排队等待」
		},
		Log: model.LogConfig{
			Directory:  "./logs",
			Level:      "info",
			MaxAgeDays: 30,
			Compress:   &compress, // §59.864
			Format:     "json",
		},
		Security: model.SecurityConfig{
			EncryptionKey: "",
		},
	}
}
