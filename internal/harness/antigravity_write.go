// The Antigravity write side: top-level `exclude` entries in
// ~/.gemini/config/skills.json (strict JSON). Disabling appends the skill
// name; enabling removes exact-name strings, dropping the exclude key when
// the last entry leaves. Entries, inherits, and unknown keys survive.

package harness

import (
	"strings"

	"github.com/zzacong/fleet/internal/jsonc"
)

// CanProject implements Adapter: skills.json top-level exclude is a lever.
func (a *AntigravityAdapter) CanProject() bool { return true }

// Project implements Adapter.
func (a *AntigravityAdapter) Project(writes []SkillWrite) (WriteReport, error) {
	rep := WriteReport{}
	if err := validateNames(writes); err != nil {
		return rep, err
	}

	read, err := a.Read(writeNames(writes))
	if err != nil {
		return WriteReport{}, err
	}

	cfg, err := loadAntigravityManifest(a.home.AntigravityManifest())
	if err != nil {
		return WriteReport{}, err
	}
	root, exclude := cfg.root, cfg.exclude

	var fresh []string
	removedAny := false

	for _, w := range writes {
		if w.Dormant {
			continue // installed nowhere: leave any existing entry, write none
		}
		before := read.States[w.Name]
		switch w.State {
		case StateOff:
			if before == StateOff {
				continue // already excluded
			}
			if exclude == nil {
				fresh = append(fresh, w.Name)
				continue
			}
			exclude.Append(jsonc.Quote(w.Name))
			rep.Changed = append(rep.Changed, Change{Skill: w.Name, From: before, To: StateOff})
		case StateOn:
			if before != StateOff || exclude == nil {
				continue
			}
			removed := false
			for i := exclude.Len() - 1; i >= 0; i-- {
				name, ok := exclude.StringItem(i)
				if !ok || name != w.Name {
					continue
				}
				exclude.Delete(i)
				removed = true
			}
			if !removed {
				continue
			}
			removedAny = true
			rep.Changed = append(rep.Changed, Change{Skill: w.Name, From: StateOff, To: StateOn})
		}
	}

	if exclude == nil && len(fresh) > 0 {
		var b strings.Builder
		b.WriteString("[")
		for i, name := range fresh {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(jsonc.Quote(name))
		}
		b.WriteString("]")
		root.Set("exclude", b.String())
		exclude = root.Array("exclude")
		for _, name := range fresh {
			rep.Changed = append(rep.Changed, Change{Skill: name, From: read.States[name], To: StateOff})
		}
	}
	if removedAny && exclude != nil && exclude.Len() == 0 {
		root.Delete("exclude")
		exclude = nil
	}

	flagUnmanagedAntigravity(exclude, writes, &rep)

	if !allPreview(writes) {
		if err := writeIfConfigChanged(a.home.AntigravityManifest(), cfg.src, renderConfig(cfg.src, cfg.doc)); err != nil {
			return WriteReport{}, err
		}
	}
	return rep, nil
}

// flagUnmanagedAntigravity reports exclude entries no write covers.
func flagUnmanagedAntigravity(exclude *jsonc.Array, writes []SkillWrite, rep *WriteReport) {
	if exclude == nil {
		return
	}
	written := writeNameSet(writes)
	seen := map[string]bool{}
	for i := 0; i < exclude.Len(); i++ {
		name, ok := exclude.StringItem(i)
		if !ok || written[name] || seen[name] {
			continue
		}
		seen[name] = true
		flagNotTracked(rep, name)
	}
}
