package content

// FlattenHooks returns all HookDef entries from all packs in order.
func FlattenHooks(packs []*Pack) []HookDef {
	var out []HookDef
	for _, p := range packs {
		for _, h := range p.Hooks {
			if h.Layer == "" && p.Layer != "" {
				h.Layer = p.Layer
				h.Trusted = p.Trusted
			}
			out = append(out, h)
		}
	}
	return out
}

// FindHookDef returns the first HookDef with the given ID across packs,
// preferring trusted definitions over untrusted project-layer definitions.
func FindHookDef(packs []*Pack, id string) *HookDef {
	var untrustedMatch *HookDef
	for _, p := range packs {
		for i := range p.Hooks {
			if p.Hooks[i].ID != id {
				continue
			}
			h := p.Hooks[i]
			if h.Layer == "" && p.Layer != "" {
				h.Layer = p.Layer
				h.Trusted = p.Trusted
			}
			if h.IsTrusted() {
				return &h
			}
			if untrustedMatch == nil {
				cp := h
				untrustedMatch = &cp
			}
		}
	}
	return untrustedMatch
}
