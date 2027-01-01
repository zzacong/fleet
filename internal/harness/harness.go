// Package harness is fleet's one seam to the supported harnesses
// (opencode, pi, codex, claude code, Cursor/Grok Build desktop, IBM Bob,
// Antigravity, Grok Build TUI). Every adapter implements the same interface:
// detect the harness by its config directory and read per-skill enablement
// from the harness's own config. Tests build fake homes in t.TempDir() and
// run through this seam; no adapter touches the filesystem outside the
// injected home root.
package harness

import "github.com/zzacong/fleet/internal/paths"

// Harness identifies a harness fleet manages.
type Harness string

const (
	OpenCode    Harness = "opencode"
	Pi          Harness = "pi"
	Codex       Harness = "codex"
	Claude      Harness = "claude"
	Cursor      Harness = "cursor"
	Bob         Harness = "bob"
	Antigravity Harness = "antigravity"
	Grok        Harness = "grok"
)

// DisplayName is the human-facing product name for a harness. IDs stay
// stable because they are state keys, CLI arguments, and JSON fields.
func DisplayName(h Harness) string {
	switch h {
	case OpenCode:
		return "OpenCode"
	case Pi:
		return "Pi"
	case Codex:
		return "Codex"
	case Claude:
		return "Claude Code"
	case Cursor:
		return "Grok Build (Cursor)"
	case Bob:
		return "IBM Bob"
	case Antigravity:
		return "Antigravity"
	case Grok:
		return "Grok Build TUI"
	default:
		return string(h)
	}
}

// State is the per-skill enablement a harness's own config expresses.
type State string

const (
	// StateOn: the harness discovers the skill and nothing disables it.
	StateOn State = "on"
	// StateOff: the harness discovers the skill but its config disables it.
	StateOff State = "off"
	// StateAbsent: the harness cannot discover the skill at all (for
	// harnesses that discover through links, no link exists).
	StateAbsent State = "absent"
)

// ReadResult is what an adapter read observed in the harness's config.
type ReadResult struct {
	// States maps every requested skill name to its state.
	States map[string]State
	// Linked lists skill names with a link or directory in the harness's
	// own skills dir. Populated by every link-based harness (all supported
	// harnesses); nil for a harness that reaches skills only through config.
	Linked []string
	// Dialect is the legacy opencode config shape detected in the file:
	// "v1" (a `permission` object), "v2" (a `permissions` array or
	// `skills` key), or "" when no marker was found. Only opencode sets it,
	// and only for reporting/back-compat: the write side always targets
	// top-level `policies` now.
	Dialect string
	// Disables lists every skill name the harness's own config disables
	// through an exact-name entry — including names that aren't in the
	// canonical store, and including shapes fleet can't write (a codex
	// path selector, an opencode policy or permissions rule with extra
	// keys). Glob patterns
	// and blanket rules are excluded: they surface as flags, never as
	// state-tracked entries. Adapters without a config lever leave it nil.
	// Doctor grows its comparison universe from this.
	Disables []string
	// ExactDisables is the subset of Disables that is exactly the shape
	// the write side owns and can remove: the opencode three-key policy
	// deny and the legacy V1 exact deny / V2 three-key deny it migrates,
	// the pi exact exclusion, the codex simple name block, and the claude
	// "off" override. Doctor uses it to tell a fleet-owned leftover prune
	// can remove from a manual edit it can't.
	ExactDisables []string
}

// SkillWrite is one skill's desired enablement for one harness.
type SkillWrite struct {
	Name string
	// State is the desired state: StateOff ensures fleet's own marker is
	// present, StateOn ensures it is gone.
	State State
	// Dormant marks a disable the state owns but whose skill is installed
	// nowhere. An adapter never creates a new off entry for a dormant
	// write, but the name still counts as fleet-owned, so the unmanaged
	// sweep leaves an existing rule in place and stays quiet. Sync sets it
	// only when the skill index scan is complete, so an incomplete scan
	// still projects every disable.
	Dormant bool
	// DryRun marks a write that is only previewed: the adapter computes
	// its report exactly as a real write would but leaves the config file
	// untouched. Prune sets it for its no-flag listing; every other caller
	// leaves it false.
	DryRun bool
}

// Change records one enablement flip a write actually applied: the skill's
// effective state moved from From to To.
type Change struct {
	Skill string
	From  State
	To    State
}

// Flag describes a config entry that affects skill enablement but that
// fleet left untouched because it isn't fleet's own. Skill is empty when
// the entry isn't tied to one skill (blankets and patterns).
type Flag struct {
	Skill   string
	Message string
}

// WriteReport is what a Project call changed and what it left alone.
type WriteReport struct {
	Changed []Change
	Flags   []Flag
}

// Empty reports whether there is nothing to tell the user about.
func (r WriteReport) Empty() bool { return len(r.Changed) == 0 && len(r.Flags) == 0 }

// Adapter is the seam every harness read side goes through.
type Adapter interface {
	// Harness names the harness this adapter talks to.
	Harness() Harness
	// Installed reports whether the harness's config directory exists.
	Installed() bool
	// Dir is the harness's config directory, the same path Installed
	// probes.
	Dir() string
	// Read reads current enablement for the named skills. Read never
	// writes; it reports what the harness's own config expresses.
	Read(names []string) (ReadResult, error)
	// CanProject reports whether the adapter can write enablement into
	// the harness's own config. Grok Build desktop (cursor) and Bob have
	// no per-skill disable mechanism; toggles for them are a no-op with a
	// message.
	CanProject() bool
	// Project projects desired enablement into the harness's config with
	// a read-modify-write that preserves everything fleet doesn't own:
	// unknown keys, comments, formatting, and unrecognized enablement
	// entries (which are flagged, not touched). Only call it when
	// CanProject() is true. Only writes the file when something changed.
	Project(writes []SkillWrite) (WriteReport, error)
}

// All returns one adapter per supported harness, in the column order the
// skill ls table uses.
func All(p *paths.Paths) []Adapter {
	return []Adapter{
		NewOpenCode(p),
		NewPi(p),
		NewCodex(p),
		NewClaude(p),
		NewCursor(p),
		NewBob(p),
		NewAntigravity(p),
		NewGrok(p),
	}
}

// Installed returns the adapters whose harness is present on this machine,
// in All's order. Most call sites want this subset, not all.
func Installed(p *paths.Paths) []Adapter {
	var out []Adapter
	for _, a := range All(p) {
		if a.Installed() {
			out = append(out, a)
		}
	}
	return out
}
