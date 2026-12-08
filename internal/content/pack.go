package content

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Pack is a named bundle of SAP knowledge for a specific domain.
type Pack struct {
	ID               string
	Name             string
	Description      string
	Tags             []string
	Profiles         []string
	Weight           int
	Overlaps         []string
	Base             bool
	Additive         bool
	AdditivePosition string // "before" | "after"; normalised to "after" if empty

	Context    VerbositySections
	Resources  []Resource
	Tools      []ToolDef
	MCPServers []MCPServer
	Tips       []Tip

	PreambleMD   string
	Constraints  VerbositySections
	Hooks        []HookDef
	Skills       []SkillDef
	Influencers  []Influencer
	Samples      []Sample
	KnownErrors  []KnownError
	TutorialRefs []TutorialRef

	EventTypes     []EventType
	EventInstances []EventInstance

	YouTubeSources []YouTubeSource
	Videos         []Video

	DiscoveryMissions []DiscoveryMissionRef
	DiscoveryServices []DiscoveryServiceRef
	DiscoveryGuidance []DiscoveryGuidanceRef
	DiscoveryFilters  *DiscoveryProfileFilters

	LearningRefs    []LearningRef
	LearningFilters *LearningProfileFilters

	LearningForInject []LearningJourneyInjection // populated at inject time
	LearningPaths     []LearningPathDef

	Versions map[string]string
}

// Resource is a curated link within a pack.
type Resource struct {
	ID       string   `yaml:"id"`
	Title    string   `yaml:"title"`
	URL      string   `yaml:"url"`
	Type     string   `yaml:"type"`
	Tags     []string `yaml:"tags"`
	Advocate string   `yaml:"advocate,omitempty"`
	PackID   string   // set at load time, not in YAML
}

// ToolDef is an entry in the tool catalog with version detection rules.
type ToolDef struct {
	ID       string            `yaml:"id"`
	Name     string            `yaml:"name"`
	Required string            `yaml:"required"`
	Detect   ToolDetect        `yaml:"detect"`
	Install  map[string]string `yaml:"install"`
	Docs     string            `yaml:"docs"`
}

// ToolDetect holds the command and regex to detect an installed tool's version.
type ToolDetect struct {
	Command string `yaml:"command"`
	Pattern string `yaml:"pattern"`
}

// MCPServer defines an installable MCP server for this pack's domain.
type MCPServer struct {
	ID          string     `yaml:"id"`
	Name        string     `yaml:"name"`
	Description string     `yaml:"description"`
	Install     MCPInstall `yaml:"install"`
	Hosts       []string   `yaml:"hosts"`
	PackID      string     // set at load time, not in YAML
}

// MCPInstall defines how to run the MCP server.
type MCPInstall struct {
	Command string   `yaml:"command"`
	Args    []string `yaml:"args"`
	Type    string   `yaml:"type"`
}

// Tip is a single actionable tip with profile tags.
type Tip struct {
	Title   string
	Content string
	Tags    []string
	PackID  string
}

// HookDef declares a hook command to wire into an AI tool's event system.
type HookDef struct {
	ID      string   `yaml:"id"`
	Event   string   `yaml:"event"`
	Command string   `yaml:"command"`
	Tools   []string `yaml:"tools"`
	PackID  string   // set at load time, not in YAML
}

// SkillDef declares an installable skill file for an AI tool.
type SkillDef struct {
	ID          string   `yaml:"id"`
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	File        string   `yaml:"file"`
	Tools       []string `yaml:"tools"`
	Content     string
	PackID      string
}

// Influencer is a community influencer or thought leader within a pack.
type Influencer struct {
	ID     string            `yaml:"id"`
	Name   string            `yaml:"name"`
	Role   string            `yaml:"role"`
	Org    string            `yaml:"org"`
	Focus  []string          `yaml:"focus"`
	Links  map[string]string `yaml:"links"`
	PackID string            // set at load time, not in YAML
}

// Sample is a canonical code sample reference within a pack.
type Sample struct {
	ID          string   `yaml:"id"`
	Label       string   `yaml:"label"`
	URL         string   `yaml:"url"`
	Description string   `yaml:"description"`
	Tags        []string `yaml:"tags"`
	Inject      bool     `yaml:"inject"`
	PackID      string   // set at load time, not in YAML
}

// KnownError is a common SAP error pattern with its cause and fix.
type KnownError struct {
	ID      string   `yaml:"id"`
	Pattern string   `yaml:"pattern"`
	Cause   string   `yaml:"cause"`
	Fix     string   `yaml:"fix"`
	Docs    string   `yaml:"docs,omitempty"`
	Tags    []string `yaml:"tags,omitempty"`
	PackID  string
}

// TutorialRef is a curated tutorial reference in a pack's tutorials.yaml.
type TutorialRef struct {
	Slug     string `yaml:"slug"`
	Featured bool   `yaml:"featured,omitempty"`
	PackID   string // set at load time, not in YAML
}

// YouTubeSource declares a playlist or individual video in youtube.yaml.
type YouTubeSource struct {
	ID         string   `yaml:"id"`
	Type       string   `yaml:"type"`
	Name       string   `yaml:"name"`
	PlaylistID string   `yaml:"playlist_id,omitempty"`
	VideoID    string   `yaml:"video_id,omitempty"`
	Tags       []string `yaml:"tags,omitempty"`
	PackID     string
}

// Video is a resolved YouTube video (fetched from a playlist or declared individually).
type Video struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	VideoID     string    `json:"video_id"`
	Published   time.Time `json:"published"`
	Description string    `json:"description"`
	Duration    string    `json:"duration,omitempty"`
	SourceID    string    `json:"source_id"`
	Tags        []string  `json:"tags,omitempty"`
	PackID      string    `json:"pack_id"`
}

// DiscoveryYAML is the intermediate struct for unmarshaling discovery.yaml.
// Unlike most pack YAML files (top-level arrays), this is a top-level object.
type DiscoveryYAML struct {
	ProfileFilters *DiscoveryProfileFilters `yaml:"profile_filters,omitempty"`
	Missions       []DiscoveryMissionRef    `yaml:"missions,omitempty"`
	Services       []DiscoveryServiceRef    `yaml:"services,omitempty"`
	Guidance       []DiscoveryGuidanceRef   `yaml:"guidance,omitempty"`
}

// DiscoveryMissionRef is a curated mission reference in discovery.yaml.
type DiscoveryMissionRef struct {
	ID       int    `yaml:"id"`
	Name     string `yaml:"name"`
	Featured bool   `yaml:"featured,omitempty"`
	PackID   string // set at load time
}

// DiscoveryServiceRef is a curated service reference in discovery.yaml.
type DiscoveryServiceRef struct {
	ID       string `yaml:"id"`
	Name     string `yaml:"name"`
	Featured bool   `yaml:"featured,omitempty"`
	PackID   string
}

// DiscoveryGuidanceRef is a curated guidance reference in discovery.yaml.
type DiscoveryGuidanceRef struct {
	ID     string `yaml:"id"`
	Name   string `yaml:"name"`
	PackID string
}

// DiscoveryProfileFilters maps a pack to Discovery Center filter values.
type DiscoveryProfileFilters struct {
	Products   []string `yaml:"products,omitempty"`
	Categories []string `yaml:"categories,omitempty"`
	FocusTags  []string `yaml:"focus_tags,omitempty"`
}

// LearningYAML is the intermediate struct for unmarshaling learning.yaml.
type LearningYAML struct {
	ProfileFilters *LearningProfileFilters `yaml:"profile_filters,omitempty"`
	Journeys       []LearningRef           `yaml:"journeys,omitempty"`
}

// LearningRef is a curated learning journey reference in learning.yaml.
type LearningRef struct {
	Slug     string `yaml:"slug"`
	Featured bool   `yaml:"featured,omitempty"`
	PackID   string // set at load time
}

// LearningProfileFilters maps a pack to learning.sap.com filter values.
type LearningProfileFilters struct {
	Products          []string `yaml:"products,omitempty"`
	ProductCategories []string `yaml:"product_categories,omitempty"`
	Roles             []string `yaml:"roles,omitempty"`
}

// LearningJourneyInjection is a pre-resolved learning journey for context injection.
type LearningJourneyInjection struct {
	Title    string
	URL      string
	Level    string
	Duration string
}

// EventType defines a category of events and its data source.
type EventType struct {
	ID            string   `yaml:"id"`
	Name          string   `yaml:"name"`
	Description   string   `yaml:"description,omitempty"`
	Source        string   `yaml:"source"`
	RSSURL        string   `yaml:"rss_url,omitempty"`
	KhorosBoardID string   `yaml:"khoros_board_id,omitempty"`
	DefaultScope  string   `yaml:"default_scope"`
	Tags          []string `yaml:"tags,omitempty"`
	PackID        string   // set at load time
}

// EventInstance is a specific event occurrence.
type EventInstance struct {
	ID         string   `yaml:"id"`
	Type       string   `yaml:"type"`
	Title      string   `yaml:"title"`
	DateStr    string   `yaml:"date"`
	EndDateStr string   `yaml:"end_date,omitempty"`
	Location   string   `yaml:"location,omitempty"`
	Scope      string   `yaml:"scope"`
	URL        string   `yaml:"url"`
	Room       string   `yaml:"room,omitempty"`
	Speaker    string   `yaml:"speaker,omitempty"`
	Tags       []string `yaml:"tags,omitempty"`
	PackID     string   // set at load time
}

// ParseDate parses the DateStr field into time.Time.
func (e *EventInstance) ParseDate() (time.Time, error) {
	return parseEventDate(e.DateStr)
}

// ParseEndDate parses the EndDateStr field into time.Time.
func (e *EventInstance) ParseEndDate() (time.Time, error) {
	if e.EndDateStr == "" {
		return time.Time{}, nil
	}
	return parseEventDate(e.EndDateStr)
}

func parseEventDate(s string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02", time.RFC3339, time.RFC1123Z} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse date: %s", s)
}

type packMetaLocale struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

type packMeta struct {
	ID               string                    `yaml:"id"`
	Name             string                    `yaml:"name"`
	Description      string                    `yaml:"description"`
	Tags             []string                  `yaml:"tags"`
	Profiles         []string                  `yaml:"profiles"`
	Weight           int                       `yaml:"weight"`
	Overlaps         []string                  `yaml:"overlaps,omitempty"`
	Base             bool                      `yaml:"base,omitempty"`
	Additive         bool                      `yaml:"additive,omitempty"`
	AdditivePosition string                    `yaml:"additive_position,omitempty"`
	Locales          map[string]packMetaLocale `yaml:"locales,omitempty"`
	Versions         map[string]string         `yaml:"versions,omitempty"`
	Changelog        []string                  `yaml:"changelog,omitempty"`
}

// LoadPack reads all files from packDir and returns a populated Pack.
// lang selects locale-specific files and metadata overrides (e.g. "de", "fr").
// Pass "" or "en" to use the base (English) content.
func LoadPack(packDir string, lang string) (*Pack, error) {
	metaData, err := os.ReadFile(filepath.Join(packDir, "pack.yaml"))
	if err != nil {
		return nil, err
	}
	var meta packMeta
	if err := yaml.Unmarshal(metaData, &meta); err != nil {
		return nil, err
	}

	pack := &Pack{
		ID:               meta.ID,
		Name:             meta.Name,
		Description:      meta.Description,
		Tags:             meta.Tags,
		Profiles:         meta.Profiles,
		Weight:           meta.Weight,
		Overlaps:         meta.Overlaps,
		Base:             meta.Base,
		Additive:         meta.Additive,
		AdditivePosition: meta.AdditivePosition,
		Versions:         meta.Versions,
	}

	if pack.Additive && pack.AdditivePosition != "before" {
		pack.AdditivePosition = "after"
	}

	if lang != "" && lang != "en" {
		if loc, ok := meta.Locales[lang]; ok {
			if loc.Name != "" {
				pack.Name = loc.Name
			}
			if loc.Description != "" {
				pack.Description = loc.Description
			}
		}
	}

	// Context file: locale variant → expanded base → base
	contextFile := filepath.Join(packDir, "context.md")
	localeFound := false
	if lang != "" && lang != "en" {
		if loc := filepath.Join(packDir, "context."+lang+".md"); fileExists(loc) {
			contextFile = loc
			localeFound = true
		}
	}
	// If no locale variant selected, prefer the sync-expanded file when present.
	if !localeFound {
		if exp := filepath.Join(packDir, "context.expanded.md"); fileExists(exp) {
			contextFile = exp
		}
	}
	isExpanded := strings.HasSuffix(contextFile, "context.expanded.md")
	if data, err := os.ReadFile(contextFile); err == nil {
		if !isExpanded && os.Getenv("SAP_DEVS_DEV") != "" {
			ValidateContextSections(pack.ID, string(data))
		}
		pack.Context = ParseVerbositySections(string(data))
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "preamble.md")); err == nil {
		pack.PreambleMD = string(data)
	}
	constraintsFile := filepath.Join(packDir, "constraints.md")
	if lang != "" && lang != "en" {
		if loc := filepath.Join(packDir, "constraints."+lang+".md"); fileExists(loc) {
			constraintsFile = loc
		}
	}
	if data, err := os.ReadFile(constraintsFile); err == nil {
		pack.Constraints = ParseVerbositySections(string(data))
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "hook.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.Hooks)
		for i := range pack.Hooks {
			pack.Hooks[i].PackID = pack.ID
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "skills.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.Skills)
		for i := range pack.Skills {
			pack.Skills[i].PackID = pack.ID
			if pack.Skills[i].File != "" {
				if sc, readErr := os.ReadFile(filepath.Join(packDir, pack.Skills[i].File)); readErr == nil {
					pack.Skills[i].Content = string(sc)
				}
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "influencers.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.Influencers)
		for i := range pack.Influencers {
			pack.Influencers[i].PackID = pack.ID
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "samples.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.Samples)
		for i := range pack.Samples {
			pack.Samples[i].PackID = pack.ID
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "known_errors.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.KnownErrors)
		for i := range pack.KnownErrors {
			pack.KnownErrors[i].PackID = pack.ID
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "tutorials.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.TutorialRefs)
		for i := range pack.TutorialRefs {
			pack.TutorialRefs[i].PackID = pack.ID
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "youtube.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.YouTubeSources)
		for i := range pack.YouTubeSources {
			pack.YouTubeSources[i].PackID = pack.ID
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "discovery.yaml")); err == nil {
		var disc DiscoveryYAML
		_ = yaml.Unmarshal(data, &disc)
		pack.DiscoveryMissions = disc.Missions
		for i := range pack.DiscoveryMissions {
			pack.DiscoveryMissions[i].PackID = pack.ID
		}
		pack.DiscoveryServices = disc.Services
		for i := range pack.DiscoveryServices {
			pack.DiscoveryServices[i].PackID = pack.ID
		}
		pack.DiscoveryGuidance = disc.Guidance
		for i := range pack.DiscoveryGuidance {
			pack.DiscoveryGuidance[i].PackID = pack.ID
		}
		pack.DiscoveryFilters = disc.ProfileFilters
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "learning.yaml")); err == nil {
		var learn LearningYAML
		_ = yaml.Unmarshal(data, &learn)
		pack.LearningRefs = learn.Journeys
		for i := range pack.LearningRefs {
			pack.LearningRefs[i].PackID = pack.ID
		}
		pack.LearningFilters = learn.ProfileFilters
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "paths.yaml")); err == nil {
		var pathsYAML struct {
			Paths []LearningPathDef `yaml:"paths"`
		}
		_ = yaml.Unmarshal(data, &pathsYAML)
		pack.LearningPaths = pathsYAML.Paths
		for i := range pack.LearningPaths {
			pack.LearningPaths[i].PackID = pack.ID
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "event-types.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.EventTypes)
		for i := range pack.EventTypes {
			pack.EventTypes[i].PackID = pack.ID
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "event-instances.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.EventInstances)
		for i := range pack.EventInstances {
			pack.EventInstances[i].PackID = pack.ID
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "resources.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.Resources)
		for i := range pack.Resources {
			pack.Resources[i].PackID = pack.ID
		}
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "tools.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.Tools)
	}
	if data, err := os.ReadFile(filepath.Join(packDir, "mcp.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pack.MCPServers)
		for i := range pack.MCPServers {
			pack.MCPServers[i].PackID = pack.ID
		}
	}
	tipsFile := filepath.Join(packDir, "tips.md")
	if lang != "" && lang != "en" {
		if loc := filepath.Join(packDir, "tips."+lang+".md"); fileExists(loc) {
			tipsFile = loc
		}
	}
	if data, err := os.ReadFile(tipsFile); err == nil {
		pack.Tips = parseTips(string(data))
		for i := range pack.Tips {
			pack.Tips[i].PackID = pack.ID
		}
	}

	return pack, nil
}

// fileExists reports whether the file at path exists and is accessible.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// parseTips splits a Markdown file on H2 headings into individual Tip entries.
// Each tip optionally has a "Tags: a,b,c" line immediately after the heading.
func parseTips(md string) []Tip {
	var tips []Tip
	sections := strings.Split(md, "\n## ")
	for i, section := range sections {
		if i == 0 && !strings.HasPrefix(section, "## ") {
			continue // preamble before first heading — not a tip
		}
		lines := strings.SplitN(strings.TrimSpace(section), "\n", 3)
		if len(lines) == 0 {
			continue
		}
		tip := Tip{Title: strings.TrimPrefix(lines[0], "## ")}
		rest := ""
		if len(lines) >= 2 {
			if strings.HasPrefix(lines[1], "Tags:") {
				tagStr := strings.TrimPrefix(lines[1], "Tags:")
				for _, t := range strings.Split(tagStr, ",") {
					tip.Tags = append(tip.Tags, strings.TrimSpace(t))
				}
				if len(lines) >= 3 {
					rest = lines[2]
				}
			} else {
				rest = strings.Join(lines[1:], "\n")
			}
		}
		tip.Content = strings.TrimSpace(rest)
		if tip.Title != "" {
			tips = append(tips, tip)
		}
	}
	return tips
}
