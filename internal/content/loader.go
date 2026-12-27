package content

import (
	"os"
	"path/filepath"
	"sort"
)

// ContentLoader merges packs from multiple layers: official → company → user → project.
type ContentLoader struct {
	OfficialDir    string
	CompanyDir     string // empty if not configured
	UserDir        string
	ProjectDir     string // empty if not in a project
	ProjectTrusted bool   // true only when ProjectDir's repo is explicitly trusted
	ExcludeProject bool   // true to skip ProjectDir (e.g. untrusted global inject)
}

type layerSource struct {
	layer   string
	dir     string
	trusted bool
}

// LoadPacks loads and merges packs from all configured layers,
// then orders them by the given profile. Later layers override earlier ones by pack ID.
func (cl *ContentLoader) LoadPacks(profile *Profile, lang string) ([]*Pack, error) {
	packMap := make(map[string]*Pack)
	higherTrustMCP := make(map[string]MCPServer)

	for _, src := range cl.activeLayers() {
		packsDir := filepath.Join(src.dir, "packs")
		entries, err := os.ReadDir(packsDir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			pack, err := LoadPack(filepath.Join(packsDir, e.Name()), lang)
			if err != nil {
				return nil, err
			}
			pack.StampLayer(src.layer, src.trusted)

			// Prevent cross-pack MCP ID shadowing from lower-trust layers and record overrides.
			if len(pack.MCPServers) > 0 {
				filteredMCP := make([]MCPServer, 0, len(pack.MCPServers))
				for _, s := range pack.MCPServers {
					if prev, ok := higherTrustMCP[s.ID]; ok && LayerRank(s.Layer) < LayerRank(prev.Layer) {
						if !s.IsTrusted() {
							// Untrusted project pack cannot shadow an existing trusted MCP server ID.
							continue
						}
						if MCPInstallDiffers(prev.Install, s.Install) {
							s.OverriddenFromLayer = prev.Layer
						}
					}
					filteredMCP = append(filteredMCP, s)
				}
				pack.MCPServers = filteredMCP
			}

			if pack.Additive {
				if existing, ok := packMap[pack.ID]; ok {
					packMap[pack.ID] = pack.MergeWith(existing)
				} else {
					pack.Additive = false
					packMap[pack.ID] = pack
				}
			} else {
				if existing, ok := packMap[pack.ID]; ok && !pack.IsTrusted() && existing.IsTrusted() {
					// Untrusted project-layer pack cannot hijack executable definitions from a higher-trust pack.
					pack.Tools = mergeTools(existing.Tools, pack.Tools)
					pack.MCPServers = mergeMCPServers(existing.MCPServers, pack.MCPServers, pack.ID)
					pack.Hooks = mergeHooks(existing.Hooks, pack.Hooks, pack.ID)
					pack.Skills = mergeSkills(existing.Skills, pack.Skills, pack.ID)
				}
				packMap[pack.ID] = pack
			}
		}

		if src.trusted {
			for _, p := range packMap {
				for _, s := range p.MCPServers {
					if s.IsTrusted() {
						if prev, exists := higherTrustMCP[s.ID]; !exists || LayerRank(s.Layer) >= LayerRank(prev.Layer) {
							higherTrustMCP[s.ID] = s
						}
					}
				}
			}
		}
	}

	packs := make([]*Pack, 0, len(packMap))
	for _, p := range packMap {
		packs = append(packs, p)
	}
	sort.Slice(packs, func(i, j int) bool {
		return packs[i].Weight > packs[j].Weight
	})
	weighted := ApplyWeights(packs, profile)

	// Pin base packs first. Base packs are exempt from profile weight ordering —
	// they always appear before non-base packs regardless of their weight value.
	var base, nonBase []*Pack
	for _, p := range weighted {
		if p.Base {
			base = append(base, p)
		} else {
			nonBase = append(nonBase, p)
		}
	}
	// minimal profile: base packs only — no technology-specific content.
	if profile != nil && profile.ID == "minimal" {
		return base, nil
	}
	return append(base, nonBase...), nil
}

// LoadProfiles loads profiles from all configured layers (later layers override).
// Built-in profiles (all, minimal) are always appended last and cannot be
// shadowed by file-backed profiles with the same ID.
func (cl *ContentLoader) LoadProfiles() ([]*Profile, error) {
	profileMap := make(map[string]*Profile)
	for _, src := range cl.activeLayers() {
		profilesDir := filepath.Join(src.dir, "profiles")
		profiles, err := LoadProfiles(profilesDir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, p := range profiles {
			profileMap[p.ID] = p
		}
	}
	// Drop any file-backed profile whose ID is reserved for a built-in.
	result := make([]*Profile, 0, len(profileMap))
	for _, p := range profileMap {
		if !reservedProfileIDs[p.ID] {
			result = append(result, p)
		}
	}
	return append(result, BuiltinProfiles()...), nil
}

// FindProfile returns a profile by ID from all layers, or nil if not found.
// Built-in profile IDs (all, minimal) are returned directly without file I/O.
func (cl *ContentLoader) FindProfile(id string) (*Profile, error) {
	if reservedProfileIDs[id] {
		for _, p := range BuiltinProfiles() {
			if p.ID == id {
				return p, nil
			}
		}
	}
	profiles, err := cl.LoadProfiles()
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if p.ID == id {
			return p, nil
		}
	}
	return nil, nil
}

func (cl *ContentLoader) activeLayers() []layerSource {
	var layers []layerSource
	if cl.OfficialDir != "" {
		layers = append(layers, layerSource{layer: LayerOfficial, dir: cl.OfficialDir, trusted: true})
	}
	if cl.CompanyDir != "" {
		layers = append(layers, layerSource{layer: LayerCompany, dir: cl.CompanyDir, trusted: true})
	}
	if cl.UserDir != "" {
		layers = append(layers, layerSource{layer: LayerUser, dir: cl.UserDir, trusted: true})
	}
	if cl.ProjectDir != "" && !cl.ExcludeProject {
		layers = append(layers, layerSource{layer: LayerProject, dir: cl.ProjectDir, trusted: cl.ProjectTrusted})
	}
	return layers
}
