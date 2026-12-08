package config

import (
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"
)

// Config holds user-level tool configuration from ~/.config/sap-devs/config.yaml.
type Config struct {
	CompanyRepo     string          `yaml:"company_repo,omitempty"`
	Language        string          `yaml:"language,omitempty"` // e.g. "de"; empty = auto-detect from locale
	Location        string          `yaml:"location,omitempty"`
	Sync            SyncConfig      `yaml:"sync"`
	Tip             TipConfig       `yaml:"tip,omitempty"`
	Events          EventsConfig    `yaml:"events,omitempty"`
	Tutorial        TutorialConfig  `yaml:"tutorial,omitempty"`
	ExperienceLevel string          `yaml:"experience_level,omitempty"`
	Service         ServiceConfig   `yaml:"service,omitempty"`
	Tray            TrayConfig      `yaml:"tray,omitempty"`
	MCP             MCPServerConfig `yaml:"mcp,omitempty"`
}

// MCPServerConfig controls delegation from `sap-devs mcp serve` to the hosted developers.sap.com MCP server.
type MCPServerConfig struct {
	HostedURL string `yaml:"hosted_url,omitempty"`
	LocalOnly bool   `yaml:"local_only,omitempty"`
}

// DefaultHostedMCPURL is the default base URL for the hosted developers.sap.com MCP server.
const DefaultHostedMCPURL = "https://developers.sap.com"

// EffectiveHostedURL returns the configured hosted MCP base URL or the default.
func (m MCPServerConfig) EffectiveHostedURL() string {
	if m.HostedURL != "" {
		return m.HostedURL
	}
	return DefaultHostedMCPURL
}

// SyncConfig controls per-category TTLs for background content refresh.
type SyncConfig struct {
	Tips      time.Duration `yaml:"tips"`
	Tools     time.Duration `yaml:"tools"`
	Advocates time.Duration `yaml:"advocates"`
	Resources time.Duration `yaml:"resources"`
	Context   time.Duration `yaml:"context"`
	MCP       time.Duration `yaml:"mcp"`
	Events    time.Duration `yaml:"events"`
	YouTube   time.Duration `yaml:"youtube"`
	News      time.Duration `yaml:"news"`
	Discovery time.Duration `yaml:"discovery"`
	Tutorials time.Duration `yaml:"tutorials"`
	Learning  time.Duration `yaml:"learning"`
	Disabled  bool          `yaml:"disabled"`
}

// TipConfig controls tip display behaviour.
type TipConfig struct {
	Rotation string `yaml:"rotation,omitempty"` // "daily" | "hourly" | "session"; empty = "daily"
}

// EventsConfig controls event filtering and notification behaviour.
type EventsConfig struct {
	LocalRadius    int    `yaml:"local_radius,omitempty"`
	RegionalRadius int    `yaml:"regional_radius,omitempty"`
	NotifyDays     int    `yaml:"notify_days,omitempty"`
	NotifyMethod   string `yaml:"notify_method,omitempty"`
}

// TutorialConfig controls tutorial display behaviour.
type TutorialConfig struct {
	Interactive bool `yaml:"interactive,omitempty"`
}

// ServiceConfig controls the OS-native background scheduler.
type ServiceConfig struct {
	Interval time.Duration `yaml:"interval"`
}

// TrayConfig controls the optional GUI tray companion.
type TrayConfig struct {
	Autostart bool   `yaml:"autostart,omitempty"`
	Theme     string `yaml:"theme,omitempty"`
}

func (e EventsConfig) EffectiveLocalRadius() int {
	if e.LocalRadius > 0 {
		return e.LocalRadius
	}
	return 200
}

func (e EventsConfig) EffectiveRegionalRadius() int {
	if e.RegionalRadius > 0 {
		return e.RegionalRadius
	}
	return 800
}

func (e EventsConfig) EffectiveNotifyDays() int {
	if e.NotifyDays > 0 {
		return e.NotifyDays
	}
	return 7
}

// Profile holds the user's active developer persona.
type Profile struct {
	ID string `yaml:"id"`
}

// Default returns a Config with factory defaults applied.
func Default() *Config {
	return &Config{
		Sync: SyncConfig{
			Tips:      24 * time.Hour,
			Tools:     24 * time.Hour,
			Advocates: 72 * time.Hour,
			Resources: 168 * time.Hour,
			Context:   168 * time.Hour,
			MCP:       168 * time.Hour,
			Events:    4 * time.Hour,
			YouTube:   6 * time.Hour,
			News:      2 * time.Hour,
			Discovery: 168 * time.Hour, // 7 days
			Tutorials: 168 * time.Hour, // 7 days
			Learning:  168 * time.Hour, // 7 days
		},
		Service: ServiceConfig{
			Interval: 6 * time.Hour,
		},
	}
}

// Load reads config.yaml from configDir. Returns defaults if the file does not exist.
func Load(configDir string) (*Config, error) {
	cfg := Default()
	path := filepath.Join(configDir, "config.yaml")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	return cfg, yaml.Unmarshal(data, cfg)
}

// Save writes the config to configDir/config.yaml, creating the directory if needed.
func (c *Config) Save(configDir string) error {
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(configDir, "config.yaml"), data, 0600)
}

// LoadProfile reads profile.yaml from configDir. Returns empty profile if file does not exist.
func LoadProfile(configDir string) (*Profile, error) {
	p := &Profile{}
	path := filepath.Join(configDir, "profile.yaml")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	return p, yaml.Unmarshal(data, p)
}

// SaveProfile writes the profile to configDir/profile.yaml.
func SaveProfile(configDir string, p *Profile) error {
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return err
	}
	data, err := yaml.Marshal(p)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(configDir, "profile.yaml"), data, 0600)
}
