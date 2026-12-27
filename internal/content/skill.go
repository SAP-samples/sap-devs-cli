package content

// FlattenSkills returns all SkillDef entries from all packs in order.
func FlattenSkills(packs []*Pack) []SkillDef {
	var out []SkillDef
	for _, p := range packs {
		for _, s := range p.Skills {
			if s.Layer == "" && p.Layer != "" {
				s.Layer = p.Layer
				s.Trusted = p.Trusted
			}
			out = append(out, s)
		}
	}
	return out
}

// FindSkillDef returns the first SkillDef with the given ID across packs,
// preferring trusted definitions over untrusted project-layer definitions.
func FindSkillDef(packs []*Pack, id string) *SkillDef {
	var untrustedMatch *SkillDef
	for _, p := range packs {
		for i := range p.Skills {
			if p.Skills[i].ID != id {
				continue
			}
			s := p.Skills[i]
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
