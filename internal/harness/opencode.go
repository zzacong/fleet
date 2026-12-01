package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"

	"github.com/zzacong/fleet/internal/jsonc"
	"github.com/zzacong/fleet/internal/paths"
)

// OpenCode reads ~/.config/opencode/opencode.jsonc. Fleet's own deny is a
// hard-deny `policies` statement: {action: "skill.use", resource, effect:
// "deny"}. The older shapes — `permission.skill` (V1, a string shorthand or
// pattern map) and `permissions` rules ({action, resource, effect}) — are
// still read so a file fleet has not migrated yet reports its real state.
//
// Every shape uses "last matching rule wins". Policies only ever tighten
// what permissions allow, so a matching policy deny turns the skill off even
// when a permission rule would leave it on; a policy allow never lifts a
// permission deny. A deny hides the skill from the catalog, ask and allow do
// not. opencode scans the canonical store natively, so without a matching
// deny every skill is on.
type OpenCodeAdapter struct {
	home *paths.Paths
}

// NewOpenCode builds the opencode adapter under an injected home root.
func NewOpenCode(p *paths.Paths) *OpenCodeAdapter { return &OpenCodeAdapter{home: p} }

// Harness implements Adapter.
func (a *OpenCodeAdapter) Harness() Harness { return OpenCode }

// Installed implements Adapter.
func (a *OpenCodeAdapter) Installed() bool { return isDir(a.home.OpenCodeDir()) }

// Dir implements Adapter.
func (a *OpenCodeAdapter) Dir() string { return a.home.OpenCodeDir() }

// Read implements Adapter.
func (a *OpenCodeAdapter) Read(names []string) (ReadResult, error) {
	res := ReadResult{States: onForAll(names)}
	res.Linked = linkedNames(a.home.OpenCodeSkills(), names)

	body, err := os.ReadFile(a.home.OpenCodeConfig())
	if err != nil {
		if os.IsNotExist(err) {
			return res, nil
		}
		return ReadResult{}, err
	}

	var cfg struct {
		Permission  json.RawMessage `json:"permission"`
		Permissions []v2Rule        `json:"permissions"`
		Policies    []policyRule    `json:"policies"`
		Skills      json.RawMessage `json:"skills"`
	}
	if err := jsonc.Unmarshal(body, &cfg); err != nil {
		return ReadResult{}, fmt.Errorf("parse %s: %w", filepath.Base(a.home.OpenCodeConfig()), err)
	}

	res.Dialect = detectDialect(cfg.Permission, cfg.Permissions != nil, cfg.Skills)

	// V1 baseline: permission.skill, evaluated per dialect semantics. The
	// rules are parsed once: the state loop evaluates them per name, and
	// the exact denies among them feed Disables.
	var v1Rules []skillRule
	if len(cfg.Permission) > 0 {
		var perm struct {
			Skill json.RawMessage `json:"skill"`
		}
		if err := json.Unmarshal(cfg.Permission, &perm); err != nil {
			return ReadResult{}, fmt.Errorf("parse permission in %s: %w", filepath.Base(a.home.OpenCodeConfig()), err)
		}
		rules, err := parseV1SkillRules(perm.Skill)
		if err != nil {
			return ReadResult{}, fmt.Errorf("parse permission.skill in %s: %w", filepath.Base(a.home.OpenCodeConfig()), err)
		}
		v1Rules = rules
		for _, name := range names {
			if effect, matched := lastMatchingEffect(v1Rules, name); matched {
				res.States[name] = effectState(effect)
			}
		}
	}

	// V2 rules decide next: V2 auto-migrates V1 keys, so in a mixed file
	// the V2 ruleset is what the running opencode enforces.
	for _, name := range names {
		matched := false
		var effect string
		for _, rule := range cfg.Permissions {
			if rule.action != "skill" && rule.action != "*" {
				continue
			}
			if !matchPattern(rule.resource, name) {
				continue
			}
			effect = rule.effect
			matched = true
		}
		if matched {
			res.States[name] = effectState(effect)
		}
	}

	// Policies decide last and can only tighten: a matching policy deny
	// turns the skill off even when a permission rule allows it. A policy
	// allow never lifts a permission deny, so it leaves the state alone.
	for _, name := range names {
		matched := false
		var effect string
		for _, rule := range cfg.Policies {
			if rule.action != "skill.use" {
				continue
			}
			if !matchPattern(rule.resource, name) {
				continue
			}
			effect = rule.effect
			matched = true
		}
		if matched && effect == "deny" {
			res.States[name] = StateOff
		}
	}

	res.Disables, res.ExactDisables = openCodeDisables(v1Rules, cfg.Permissions, cfg.Policies)
	return res, nil
}

// openCodeDisables collects the exact-name deny entries in the config:
// policy rules, V2 permission rules, and V1 map keys with an exact resource,
// sorted. All three shapes count — a legacy deny still disables a file that
// also carries policies. The string shorthand, patterns, and wildcard
// actions are not exact entries. The second return is the subset that is
// exactly the shape the write side removes: V1 exact entries, three-key V2
// rules, and three-key policy rules. A rule with extra keys still disables,
// but fleet can't remove it, so it stays out of the exact set.
func openCodeDisables(v1 []skillRule, v2 []v2Rule, policies []policyRule) (all, exact []string) {
	seen := map[string]bool{}
	seenExact := map[string]bool{}
	add := func(name string, isExact bool) {
		if name == "" || isGlobPattern(name) {
			return
		}
		if !seen[name] {
			seen[name] = true
			all = append(all, name)
		}
		if isExact && !seenExact[name] {
			seenExact[name] = true
			exact = append(exact, name)
		}
	}
	for _, rule := range v1 {
		if rule.effect == "deny" {
			add(rule.pattern, true)
		}
	}
	for _, rule := range v2 {
		if rule.action == "skill" && rule.effect == "deny" {
			add(rule.resource, rule.exact)
		}
	}
	for _, rule := range policies {
		if rule.action == "skill.use" && rule.effect == "deny" {
			add(rule.resource, rule.exact)
		}
	}
	sort.Strings(all)
	sort.Strings(exact)
	return all, exact
}

type v2Rule struct {
	action   string
	resource string
	effect   string
	// exact is true when the rule object held exactly the three keys fleet
	// writes (action, resource, effect); an extra key makes it unremovable.
	exact bool
}

func (r *v2Rule) UnmarshalJSON(data []byte) error {
	var raw struct {
		Action   string `json:"action"`
		Resource string `json:"resource"`
		Effect   string `json:"effect"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.action, r.resource, r.effect = raw.Action, raw.Resource, raw.Effect
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err == nil {
		r.exact = len(keys) == 3
	}
	return nil
}

// policyRule is one top-level policies statement. exact is true when the
// object holds exactly the three keys fleet writes (action, resource,
// effect); an extra key makes it unremovable.
type policyRule struct {
	action   string
	resource string
	effect   string
	exact    bool
}

func (r *policyRule) UnmarshalJSON(data []byte) error {
	var raw struct {
		Action   string `json:"action"`
		Resource string `json:"resource"`
		Effect   string `json:"effect"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.action, r.resource, r.effect = raw.Action, raw.Resource, raw.Effect
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err == nil {
		r.exact = len(keys) == 3
	}
	return nil
}

type skillRule struct {
	pattern string
	effect  string
}

// parseV1SkillRules decodes permission.skill in key order: either a string
// shorthand (one rule for every skill) or a pattern→effect map. JSON object
// key order matters ("last matching rule wins"), which map decoding loses,
// so the rules are read as an ordered token stream.
func parseV1SkillRules(raw []byte) ([]skillRule, error) {
	if len(raw) == 0 {
		return nil, nil
	}

	var shorthand string
	if err := json.Unmarshal(raw, &shorthand); err == nil {
		return []skillRule{{pattern: "*", effect: shorthand}}, nil
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil {
		return nil, err
	} else if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf("expected an object or string, got %v", tok)
	}

	var rules []skillRule
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		pattern, _ := keyTok.(string)

		valTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		effect, _ := valTok.(string)

		if pattern != "" && effect != "" {
			rules = append(rules, skillRule{pattern: pattern, effect: effect})
		}
	}
	if _, err := dec.Token(); err != nil { // closing '}'
		return nil, err
	}
	return rules, nil
}

// lastMatchingEffect returns the effect of the last rule whose pattern
// matches the skill name.
func lastMatchingEffect(rules []skillRule, name string) (string, bool) {
	effect := ""
	matched := false
	for _, r := range rules {
		if matchPattern(r.pattern, name) {
			effect = r.effect
			matched = true
		}
	}
	return effect, matched
}

// effectState maps a permission effect to a per-skill state: only deny
// hides a skill from opencode; allow and ask leave it on.
func effectState(effect string) State {
	if effect == "deny" {
		return StateOff
	}
	return StateOn
}

// detectDialect reports which legacy marker the config carries, for
// diagnostics only: the write side now always targets top-level `policies`.
// Presence of the V2 `permissions` array or either `skills` shape is a V2
// marker; the V1 `permission` object marks V1. A file whose only marker is
// the V1-shaped `skills: {paths, urls}` object is not V1 — V2's decoder
// silently skips that shape.
func detectDialect(permission json.RawMessage, hasPermissions bool, skills json.RawMessage) string {
	switch {
	case hasPermissions:
		return "v2"
	case permission != nil:
		return "v1"
	case len(skills) > 0:
		return "v2"
	default:
		return ""
	}
}

// matchPattern reports whether a glob pattern (as used by opencode
// permission rules and pi exclusion globs) matches a skill name. An empty
// pattern never matches.
func matchPattern(pattern, name string) bool {
	if pattern == "" {
		return false
	}
	ok, err := path.Match(pattern, name)
	return err == nil && ok
}
