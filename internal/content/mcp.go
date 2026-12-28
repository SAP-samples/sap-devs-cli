package content

// FlattenMCPServers returns all MCPServer entries from all packs in order.
func FlattenMCPServers(packs []*Pack) []MCPServer {
	var out []MCPServer
	for _, p := range packs {
		for _, s := range p.MCPServers {
			if s.Layer == "" && p.Layer != "" {
				s.Layer = p.Layer
				s.Trusted = p.Trusted
			}
			out = append(out, s)
		}
	}
	return out
}

// FindMCPServer returns the first MCPServer with the given ID across packs,
// preferring trusted definitions over untrusted project-layer definitions.
func FindMCPServer(packs []*Pack, id string) *MCPServer {
	var untrustedMatch *MCPServer
	for _, p := range packs {
		for i := range p.MCPServers {
			if p.MCPServers[i].ID != id {
				continue
			}
			s := p.MCPServers[i]
			if s.Layer == "" && p.Layer != "" {
				s.Layer = p.Layer
				s.Trusted = p.Trusted
			}
			if s.IsTrusted() {
				return &s
			}
			if untrustedMatch == nil {
				cp := s
				untrustedMatch = &cp
			}
		}
	}
	return untrustedMatch
}
