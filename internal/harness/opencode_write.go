// The opencode write side: project desired enablement into
// ~/.config/opencode/opencode.jsonc as hard-deny `policies` statements
// ({action: "skill.use", resource, effect: "deny"}). The older
// `permission.skill` and `permissions` skill denies are still understood on
// read, and a fleet-shaped exact entry is migrated into a policy when fleet
// next writes that skill. Everything fleet doesn't own — comments, unknown
// keys, formatting, foreign rules — survives the read-modify-write untouched.

package harness

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/zzacong/fleet/internal/jsonc"
)

// CanProject implements Adapter: opencode has a config lever.
func (a *OpenCodeAdapter) CanProject() bool { return true }

// Project implements Adapter.
func (a *OpenCodeAdapter) Project(writes []SkillWrite) (WriteReport, error) {
	rep := WriteReport{}
	if err := validateNames(writes); err != nil {
		return rep, err
	}

	read, err := a.Read(writeNames(writes))
	if err != nil {
		return WriteReport{}, err
	}

	src, err := readConfig(a.home.OpenCodeConfig())
	if err != nil {
		return WriteReport{}, err
	}
	doc, err := parseJSONConfig(src)
	if err != nil {
		return WriteReport{}, fmt.Errorf("parse %s: %w", filepath.Base(a.home.OpenCodeConfig()), err)
	}
	root := doc.RootObject()
	if root == nil {
		return WriteReport{}, fmt.Errorf("%s must contain a JSON object", filepath.Base(a.home.OpenCodeConfig()))
	}

	if err := projectOpenCodePolicies(root, writes, read, &rep); err != nil {
		return WriteReport{}, err
	}

	flagUnmanagedOpenCode(root, writes, &rep)

	if !allPreview(writes) {
		if err := writeIfConfigChanged(a.home.OpenCodeConfig(), src, renderConfig(src, doc)); err != nil {
			return WriteReport{}, err
		}
	}
	return rep, nil
}

// flagUnmanagedOpenCode reports deny entries no write covers: exact-name
// entries for skills fleet isn't tracking, plus pattern and blanket rules
// fleet can never own. Written skills are handled by their own write, so
// the sweep skips them — and skips patterns whose effect on a written
// skill that write already reported.
func flagUnmanagedOpenCode(root *jsonc.Object, writes []SkillWrite, rep *WriteReport) {
	written := writeNameSet(writes)
	if policies := root.Array("policies"); policies != nil {
		for i := 0; i < policies.Len(); i++ {
			o := policies.ObjectItem(i)
			if o == nil {
				continue
			}
			action, okA := o.String("action")
			resource, okR := o.String("resource")
			effect, okE := o.String("effect")
			if !okA || !okR || !okE || effect != "deny" || action != "skill.use" {
				continue
			}
			if written[resource] {
				continue // a write manages this skill
			}
			if isGlobPattern(resource) {
				if patternCoversWrite(resource, writes) {
					continue // the write for that skill already reported it
				}
				flagForeign(rep, fmt.Sprintf("policies rule for %q (action %q, effect deny) is not fleet's", resource, action))
				continue
			}
			flagNotTracked(rep, resource)
		}
	}
	if perms := root.Array("permissions"); perms != nil {
		for i := 0; i < perms.Len(); i++ {
			o := perms.ObjectItem(i)
			if o == nil {
				continue
			}
			action, okA := o.String("action")
			resource, okR := o.String("resource")
			effect, okE := o.String("effect")
			if !okA || !okR || !okE || effect != "deny" || (action != "skill" && action != "*") {
				continue
			}
			if written[resource] {
				continue // a write manages this skill
			}
			if action == "*" || isGlobPattern(resource) {
				if patternCoversWrite(resource, writes) {
					continue // the write for that skill already reported it
				}
				flagForeign(rep, fmt.Sprintf("permissions rule for %q (action %q, effect deny) is not fleet's", resource, action))
				continue
			}
			flagNotTracked(rep, resource)
		}
	}

	perm := root.Obj("permission")
	if perm == nil {
		return
	}
	if shorthand, ok := perm.String("skill"); ok {
		if shorthand == "deny" {
			flagForeign(rep, `permission.skill is a blanket "deny"`)
		}
		return
	}
	skill := perm.Obj("skill")
	if skill == nil {
		return
	}
	for _, kv := range skill.KVs() {
		effect, ok := jsonString(kv.RawValue)
		if !ok || effect != "deny" || written[kv.Key] {
			continue
		}
		if isGlobPattern(kv.Key) {
			if patternCoversWrite(kv.Key, writes) {
				continue // the write for that skill already reported it
			}
			flagForeign(rep, fmt.Sprintf("permission.skill rule %q (effect deny) is not fleet's", kv.Key))
			continue
		}
		flagNotTracked(rep, kv.Key)
	}
}

// projectOpenCodePolicies writes each desired state into `policies`.
// A deny is appended last so "last matching rule wins" resolves to it; an
// enable removes only fleet's exact policy deny and any legacy exact deny
// for that skill. A legacy exact deny met while projecting off is migrated
// to a policy so the deny becomes hard without changing the state.
func projectOpenCodePolicies(root *jsonc.Object, writes []SkillWrite, read ReadResult, rep *WriteReport) error {
	policies := root.Array("policies")
	if root.Has("policies") && policies == nil {
		return fmt.Errorf(`"policies" must be an array`)
	}

	// Denies to write when the policies array has to be created fresh;
	// generated values are opaque text, so they are built in one go.
	var fresh []string

	for _, w := range writes {
		if w.Dormant {
			continue // installed nowhere: leave any existing rule, write none
		}
		before := read.States[w.Name]
		switch w.State {
		case StateOff:
			// A legacy exact deny is the shape fleet wrote before the
			// policies migration: fold it into the policy so it is a hard
			// deny.
			removedLegacy := removeLegacyExactDeny(root, w.Name)
			if before == StateOff {
				if hasFleetPolicyDeny(policies, w.Name) {
					flagOpenCodePolicy(policies, w.Name, rep)
					continue
				}
				if removedLegacy {
					if policies == nil {
						fresh = append(fresh, w.Name)
					} else {
						policies.Append(openCodePolicyDeny(w.Name))
					}
					continue
				}
				// No fleet-shaped entry explains the off state: the deny is
				// foreign. Flag it and leave it alone.
				if message, denied := openCodeDenyReason(root, policies, w.Name); denied {
					rep.Flags = append(rep.Flags, Flag{Skill: w.Name, Message: message})
					continue
				}
			}
			if policies == nil {
				fresh = append(fresh, w.Name)
				continue
			}
			// Replace any earlier fleet entry a later allow overrode, then
			// append so this deny is the last matching rule.
			removeFleetPolicyDenies(policies, w.Name)
			policies.Append(openCodePolicyDeny(w.Name))
			if before != StateOff {
				rep.Changed = append(rep.Changed, Change{Skill: w.Name, From: before, To: StateOff})
			}
		case StateOn:
			if before != StateOff {
				continue
			}
			removedPolicy := removeFleetPolicyDenies(policies, w.Name)
			removedLegacy := removeLegacyExactDeny(root, w.Name)
			if message, denied := openCodeDenyReason(root, policies, w.Name); denied {
				rep.Flags = append(rep.Flags, Flag{Skill: w.Name, Message: message})
				continue
			}
			if removedPolicy || removedLegacy {
				rep.Changed = append(rep.Changed, Change{Skill: w.Name, From: StateOff, To: StateOn})
			}
		}
	}

	if policies == nil && len(fresh) > 0 {
		root.Set("policies", openCodePolicyDenyList(fresh))
		for _, name := range fresh {
			if read.States[name] == StateOff {
				continue // migrated an existing deny: the state did not flip
			}
			rep.Changed = append(rep.Changed, Change{Skill: name, From: read.States[name], To: StateOff})
		}
	}
	return nil
}

// openCodePolicyDeny renders fleet's policy deny, padded inside the braces to
// match the hand-written style in opencode.jsonc.
func openCodePolicyDeny(name string) string {
	return fmt.Sprintf(`{ "action": "skill.use", "resource": %s, "effect": "deny" }`, jsonc.Quote(name))
}

// openCodePolicyDenyList renders a whole policies array compactly.
func openCodePolicyDenyList(names []string) string {
	var b strings.Builder
	b.WriteString("[")
	for i, name := range names {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(openCodePolicyDeny(name))
	}
	b.WriteString("]")
	return b.String()
}

// openCodeIsFleetPolicyDeny reports whether the parsed statement is exactly
// the shape fleet writes: three keys, action "skill.use", the exact
// resource, effect deny. Anything else — extra keys, patterns — isn't
// fleet's to remove.
func openCodeIsFleetPolicyDeny(o *jsonc.Object, name string) bool {
	if o == nil || len(o.Keys()) != 3 {
		return false
	}
	action, okA := o.String("action")
	resource, okR := o.String("resource")
	effect, okE := o.String("effect")
	return okA && okR && okE && action == "skill.use" && resource == name && effect == "deny"
}

// hasFleetPolicyDeny reports whether policies already carries fleet's exact
// deny for name.
func hasFleetPolicyDeny(policies *jsonc.Array, name string) bool {
	if policies == nil {
		return false
	}
	for i := 0; i < policies.Len(); i++ {
		if openCodeIsFleetPolicyDeny(policies.ObjectItem(i), name) {
			return true
		}
	}
	return false
}

// removeFleetPolicyDenies removes every exact fleet policy deny for name and
// reports whether anything went.
func removeFleetPolicyDenies(policies *jsonc.Array, name string) bool {
	if policies == nil {
		return false
	}
	removed := false
	for i := policies.Len() - 1; i >= 0; i-- {
		if openCodeIsFleetPolicyDeny(policies.ObjectItem(i), name) {
			policies.Delete(i)
			removed = true
		}
	}
	return removed
}

// flagOpenCodePolicy reports a deny that already holds but isn't fleet's own
// exact policy entry.
func flagOpenCodePolicy(policies *jsonc.Array, name string, rep *WriteReport) {
	rule, exact, found := policyWinner(policies, name)
	if found && rule.effect == "deny" && !exact {
		rep.Flags = append(rep.Flags, Flag{Skill: name, Message: fmt.Sprintf("still disabled by a policies rule for %q — left alone", rule.resource)})
	}
}

// policyWinner returns the last skill.use policy matching name and whether
// that rule is exactly fleet's own deny shape for the skill.
func policyWinner(policies *jsonc.Array, name string) (rule policyRule, exact bool, found bool) {
	if policies == nil {
		return rule, false, false
	}
	for i := 0; i < policies.Len(); i++ {
		o := policies.ObjectItem(i)
		if o == nil {
			continue // generated this round, or not an object
		}
		action, okA := o.String("action")
		resource, okR := o.String("resource")
		effect, okE := o.String("effect")
		if !okA || !okR || !okE || action != "skill.use" {
			continue
		}
		if !matchPattern(resource, name) {
			continue
		}
		rule = policyRule{action: action, resource: resource, effect: effect}
		exact, found = openCodeIsFleetPolicyDeny(o, name), true
	}
	return rule, exact, found
}

// removeLegacyExactDeny removes a V1 exact-name deny key or a V2 fleet-shape
// three-key deny rule selecting name. Pattern rules, shorthands, extra-key
// rules, and non-deny effects stay.
func removeLegacyExactDeny(root *jsonc.Object, name string) bool {
	removed := false
	if perm := root.Obj("permission"); perm != nil {
		if skill := perm.Obj("skill"); skill != nil {
			if effect, ok := skill.String(name); ok && effect == "deny" {
				removed = skill.Delete(name) || removed
			}
		}
	}
	if perms := root.Array("permissions"); perms != nil {
		for i := perms.Len() - 1; i >= 0; i-- {
			if openCodeIsFleetDeny(perms.ObjectItem(i), name) {
				perms.Delete(i)
				removed = true
			}
		}
	}
	return removed
}

// openCodeDenyReason reports the rule that still disables name after fleet's
// own entries are gone. Policies are checked first because a policy deny
// wins regardless of permissions; then the legacy shapes, where V2
// overrides V1 (opencode auto-migrates V1 keys).
func openCodeDenyReason(root *jsonc.Object, policies *jsonc.Array, name string) (string, bool) {
	if rule, _, found := policyWinner(policies, name); found && rule.effect == "deny" {
		return fmt.Sprintf("still disabled by a policies rule for %q — left alone", rule.resource), true
	}

	var v1Rule skillRule
	v1Found := false
	if perm := root.Obj("permission"); perm != nil {
		v1Rule, _, v1Found = v1Winner(v1RulesFromDoc(perm), name)
	}
	if perms := root.Array("permissions"); perms != nil {
		if rule, _, found := v2Winner(perms, name); found {
			if rule.effect == "deny" {
				return fmt.Sprintf("still disabled by a permissions rule for %q — left alone", rule.resource), true
			}
			return "", false
		}
	}
	if v1Found && v1Rule.effect == "deny" {
		return fmt.Sprintf("still disabled by permission.skill rule %q — left alone", v1Rule.pattern), true
	}
	return "", false
}

// v1RulesFromDoc extracts permission.skill as an ordered rule list, from
// either the pattern map or the string shorthand form.
func v1RulesFromDoc(perm *jsonc.Object) []skillRule {
	if !perm.Has("skill") {
		return nil
	}
	if o := perm.Obj("skill"); o != nil {
		var rules []skillRule
		for _, kv := range o.KVs() {
			effect, ok := jsonString(kv.RawValue)
			if !ok {
				continue // not a shape fleet models; the write side leaves it alone
			}
			rules = append(rules, skillRule{pattern: kv.Key, effect: effect})
		}
		return rules
	}
	if shorthand, ok := perm.String("skill"); ok {
		return []skillRule{{pattern: "*", effect: shorthand}}
	}
	return nil
}

// v1Winner returns the last rule matching name and whether that rule is an
// exact-name entry (the shape fleet writes and manages).
func v1Winner(rules []skillRule, name string) (rule skillRule, exact bool, found bool) {
	for _, r := range rules {
		if !matchPattern(r.pattern, name) {
			continue
		}
		rule, exact, found = r, r.pattern == name, true
	}
	return rule, exact, found
}

// openCodeIsFleetDeny reports whether the parsed legacy V2 rule is exactly
// the shape fleet wrote: three keys, action "skill", the exact resource,
// effect deny. Anything else — extra keys, patterns, wildcard actions —
// isn't fleet's to remove.
func openCodeIsFleetDeny(o *jsonc.Object, name string) bool {
	if o == nil || len(o.Keys()) != 3 {
		return false
	}
	action, okA := o.String("action")
	resource, okR := o.String("resource")
	effect, okE := o.String("effect")
	return okA && okR && okE && action == "skill" && resource == name && effect == "deny"
}

// v2Winner returns the last legacy permissions rule matching name and
// whether that rule is exactly fleet's own deny shape for the skill.
func v2Winner(perms *jsonc.Array, name string) (rule v2Rule, exact bool, found bool) {
	for i := 0; i < perms.Len(); i++ {
		o := perms.ObjectItem(i)
		if o == nil {
			continue // generated this round, or not an object
		}
		action, okA := o.String("action")
		resource, okR := o.String("resource")
		effect, okE := o.String("effect")
		if !okA || !okR || !okE {
			continue
		}
		if (action != "skill" && action != "*") || !matchPattern(resource, name) {
			continue
		}
		rule = v2Rule{action: action, resource: resource, effect: effect}
		exact, found = openCodeIsFleetDeny(o, name), true
	}
	return rule, exact, found
}
