package pi

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bydlak-ai/bydlak/internal/managedskills"
)

// ManagedSkillsSnapshot freezes managed revisions for the life of one host.
// Delegation can select another checkout's cached entries, never update them.
func ManagedSkillsSnapshot(cwd, scope string, entries []managedskills.Entry) func(string) []Skill {
	global := map[string]Skill{}
	local := map[string]map[string]Skill{}
	for _, entry := range entries {
		fm := parseFrontmatter(entry.Instructions)
		description := strings.TrimSpace(fm["description"])
		if description == "" {
			description = entry.Name
		}
		skill := Skill{
			Name:                   entry.Name,
			Description:            description,
			CachedInstructions:     entry.Instructions,
			DisableModelInvocation: strings.EqualFold(fm["disable-model-invocation"], "true"),
		}
		if entry.Scope == "" {
			skill.Scope = SkillGlobal
			global[entry.Name] = skill
		} else {
			skill.Scope = SkillLocal
			if local[entry.Scope] == nil {
				local[entry.Scope] = map[string]Skill{}
			}
			local[entry.Scope][entry.Name] = skill
		}
	}
	return func(root string) []Skill {
		checkout := scope
		if filepath.Clean(root) != filepath.Clean(cwd) && len(local) > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			checkout, _ = managedskills.CheckoutRoot(ctx, root)
		}
		inCheckout := local[checkout]
		out := make([]Skill, 0, len(global)+len(inCheckout))
		for _, skill := range inCheckout {
			out = append(out, skill)
		}
		for name, skill := range global {
			if _, overridden := inCheckout[name]; !overridden {
				out = append(out, skill)
			}
		}
		slices.SortFunc(out, func(a, b Skill) int { return strings.Compare(a.Name, b.Name) })
		return out
	}
}

func (o Options) skillsForRoot(root string) []Skill {
	unmanaged := LoadSkills(root, o.AgentDir)
	if o.ManagedSkills == nil {
		return unmanaged
	}
	managed := o.ManagedSkills(root)
	seen := make(map[string]bool, len(managed))
	for _, skill := range managed {
		seen[skill.Name] = true
	}
	for _, skill := range unmanaged {
		if !seen[skill.Name] {
			managed = append(managed, skill)
		}
	}
	return managed
}
