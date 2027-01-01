// The per-agent skills-dir surface, both halves: managed custom-skill
// links (the write side of link-based discovery) and link classification
// (what sync removes, what doctor reports, what is never touched).
//
// Every harness reaches skills outside the canonical store only through a
// symlink named after the skill in its own skills dir, so each custom skill
// gets one link per harness — pointed at the resolved custom home (a
// tracked collection or ~/.config/fleet/skills). By construction these links
// never target the canonical store: a link into ~/.agents/skills would
// make the native scanners see the skill twice, and it would make the link
// indistinguishable from the skills CLI's redundant per-agent links.
//
// For harnesses that scan the canonical store natively those per-agent
// links are redundant double-coverage; sync removes them. Everything else
// found in a skills dir is classified here so sync and doctor can act on
// exactly what fleet owns — and nothing else.

package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/zzacong/fleet/internal/paths"
)

// LinkAction says what a LinkSkill call did to the harness's skills dir.
type LinkAction string

const (
	// LinkCreated: the link did not exist and was made.
	LinkCreated LinkAction = "created"
	// LinkRepointed: an existing symlink pointed elsewhere and now targets
	// the repo (e.g. the skills CLI's link to the canonical store, left
	// dangling by the move).
	LinkRepointed LinkAction = "repointed"
	// LinkUnchanged: the link already targeted the repo.
	LinkUnchanged LinkAction = "unchanged"
	// LinkSkipped: something fleet doesn't own is in the way.
	LinkSkipped LinkAction = "skipped"
)

// LinkChange is the outcome of one managed-link action.
type LinkChange struct {
	Action LinkAction
	// From is the link's previous target for LinkRepointed.
	From string
	// Note explains a LinkSkipped.
	Note string
}

// SkillLinker is the write side of link-based discovery, implemented by
// every harness that reaches extra skills through a symlink in its own
// skills dir (all supported harnesses).
type SkillLinker interface {
	// LinkSkill points the harness's <name> link at target (the skill's
	// repo dir). It creates the link when missing, repoints a symlink that
	// targets something else, and never touches a real directory or file —
	// that is the user's, so it is reported and left alone.
	LinkSkill(name, target string) (LinkChange, error)
}

// LinkResult reports one harness's managed link for one custom skill.
// Unchanged links are omitted by LinkCustomSkill.
type LinkResult struct {
	Harness Harness
	Name    string
	Target  string
	Change  LinkChange
}

// LinkCustomSkill manages every managed harness's link for one custom
// skill: <harness skills dir>/<name> → target. keep, when non-nil, filters
// harnesses: a harness it rejects is left entirely alone (no link created,
// nothing removed), which is how a custom link toggle's "off" state keeps
// its link from being recreated. Harnesses with nothing left to change are
// omitted.
func LinkCustomSkill(p *paths.Paths, name, target string, keep func(Harness) bool) ([]LinkResult, error) {
	managed, err := Managed(p)
	if err != nil {
		return nil, err
	}
	var results []LinkResult
	for _, a := range managed {
		l, ok := a.(SkillLinker)
		if !ok {
			continue
		}
		if keep != nil && !keep(a.Harness()) {
			continue
		}
		change, err := l.LinkSkill(name, target)
		if err != nil {
			return nil, fmt.Errorf("link %s skill %q: %w", a.Harness(), name, err)
		}
		if change.Action != LinkUnchanged {
			results = append(results, LinkResult{Harness: a.Harness(), Name: name, Target: target, Change: change})
		}
	}
	return results, nil
}

// LinkToggleable reports whether a custom skill's enable/disable on this
// harness is its managed link. The predicate is a harness that both links
// skills (SkillLinker) and scans the canonical store natively
// (nativeScanHarnesses): a store skill needs no link there, so a link
// exists only for customs and its presence is the lever. OpenCode, Codex,
// Pi, Cursor, Bob, and Antigravity qualify. Claude is a linker but not a
// native scanner, so it keeps its config lever. Grok is a native scanner
// with a config lever, but its compat scanners read Cursor/Claude dirs, so
// removing its own link would not reliably hide a custom; it config-toggles
// customs too.
func LinkToggleable(a Adapter) bool {
	if _, ok := a.(SkillLinker); !ok {
		return false
	}
	return nativeScanHarnesses[a.Harness()] && !configToggleCustoms[a.Harness()]
}

// RemoveCustomSkillLink removes name's managed link from one harness's
// skills dir when the entry is a symlink resolving into one of customHomes.
// Foreign links, real directories and files, broken links, and links into
// the canonical store are left alone. removed reports whether a link went.
func RemoveCustomSkillLink(p *paths.Paths, a Adapter, name string, customHomes []string) (UnlinkResult, bool, error) {
	if _, ok := a.(SkillLinker); !ok || !a.Installed() {
		return UnlinkResult{}, false, nil
	}
	link := filepath.Join(skillDirPaths(p)[a.Harness()], name)
	info, err := os.Lstat(link)
	if err != nil {
		if os.IsNotExist(err) {
			return UnlinkResult{}, false, nil
		}
		return UnlinkResult{}, false, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return UnlinkResult{}, false, nil
	}
	final, err := resolveLink(link)
	if err != nil {
		return UnlinkResult{}, false, nil // symlink loop: broken, left alone
	}
	inside := false
	for _, home := range customHomes {
		if home == "" {
			continue
		}
		if pathInside(final, home) || final == filepath.Clean(home) {
			inside = true
			break
		}
	}
	if !inside {
		return UnlinkResult{}, false, nil
	}
	written, err := os.Readlink(link)
	if err != nil {
		if os.IsNotExist(err) {
			return UnlinkResult{}, false, nil
		}
		return UnlinkResult{}, false, err
	}
	if err := os.Remove(link); err != nil {
		if os.IsNotExist(err) {
			return UnlinkResult{}, false, nil
		}
		return UnlinkResult{}, false, err
	}
	return UnlinkResult{Harness: a.Harness(), Name: name, Target: written}, true, nil
}

// LinkSkill implements SkillLinker: customs reach opencode through
// ~/.config/opencode/skills (opencode scans the canonical store natively).
func (a *OpenCodeAdapter) LinkSkill(name, target string) (LinkChange, error) {
	return manageLink(a.home.OpenCodeSkills(), name, target)
}

// LinkSkill implements SkillLinker: customs reach pi through
// ~/.pi/agent/skills (pi scans the canonical store natively and follows
// directory symlinks there).
func (a *PiAdapter) LinkSkill(name, target string) (LinkChange, error) {
	return manageLink(a.home.PiSkills(), name, target)
}

// LinkSkill implements SkillLinker: customs reach codex through
// ~/.codex/skills (codex scans the canonical store natively).
func (a *CodexAdapter) LinkSkill(name, target string) (LinkChange, error) {
	return manageLink(a.home.CodexSkills(), name, target)
}

// LinkSkill implements SkillLinker: links are claude's only path to skills
// outside the canonical store.
func (a *ClaudeAdapter) LinkSkill(name, target string) (LinkChange, error) {
	return manageLink(a.home.ClaudeSkills(), name, target)
}

// LinkSkill implements SkillLinker: customs reach Cursor through
// ~/.cursor/skills.
func (a *CursorAdapter) LinkSkill(name, target string) (LinkChange, error) {
	return manageLink(a.home.CursorSkills(), name, target)
}

// LinkSkill implements SkillLinker: ~/.gemini/config/skills is the one
// global skills dir Antigravity App, IDE, and CLI all read.
func (a *AntigravityAdapter) LinkSkill(name, target string) (LinkChange, error) {
	return manageLink(a.home.AntigravitySkills(), name, target)
}

// LinkSkill implements SkillLinker: Grok Build TUI reads ~/.grok/skills.
func (a *GrokAdapter) LinkSkill(name, target string) (LinkChange, error) {
	return manageLink(a.home.GrokSkills(), name, target)
}

// LinkSkill implements SkillLinker: the link is Bob's only path to custom
// skills (repo skills are outside what Bob scans natively).
func (a *BobAdapter) LinkSkill(name, target string) (LinkChange, error) {
	return manageLink(a.home.BobSkills(), name, target)
}

// UnlinkResult reports one managed link removed from a harness's skills
// dir.
type UnlinkResult struct {
	Harness Harness
	// Name is the removed link's file name (the skill name).
	Name string
	// Target is the link's written target.
	Target string
}

// RemoveCustomLinks removes every symlink in each managed harness's
// skills dir that resolves under collectionDir: the managed custom-skill
// links of a dropped collection. Only symlinks are ever removed — real
// directories and files are the user's and stay, as do foreign links,
// redundant canonical-store links, claude's expected store links, and
// dangling or looping links that point anywhere else. (A dangling link
// whose written target sits under the collection is still the collection's,
// so it goes.) Missing skills dirs and harnesses that are not managed are
// no-ops.
// Results arrive in harness order, links sorted by name within each harness
// (os.ReadDir returns entries sorted by filename, which is what the loop
// below iterates).
func RemoveCustomLinks(p *paths.Paths, collectionDir string) ([]UnlinkResult, error) {
	collection := filepath.Clean(collectionDir)
	dirs := skillDirPaths(p)
	managed, err := Managed(p)
	if err != nil {
		return nil, err
	}
	var removed []UnlinkResult
	for _, a := range managed {
		if _, ok := a.(SkillLinker); !ok {
			continue
		}
		dir := dirs[a.Harness()]
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") {
				// The harness's own reserved namespace: never a
				// fleet-managed skill link.
				continue
			}
			link := filepath.Join(dir, entry.Name())
			info, err := os.Lstat(link)
			if err != nil {
				if os.IsNotExist(err) {
					continue // raced away: nothing to remove
				}
				return nil, err
			}
			if info.Mode()&os.ModeSymlink == 0 {
				continue
			}
			final, err := resolveLink(link)
			if err != nil {
				continue // symlink loop: broken, left alone
			}
			if !pathInside(final, collection) {
				continue
			}
			written, err := os.Readlink(link)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return nil, err
			}
			if err := os.Remove(link); err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return nil, fmt.Errorf("remove %s link %q: %w", a.Harness(), entry.Name(), err)
			}
			removed = append(removed, UnlinkResult{Harness: a.Harness(), Name: entry.Name(), Target: written})
		}
	}
	return removed, nil
}

// manageLink keeps dir/<name> a symlink to target: created when missing,
// repointed when a symlink points elsewhere, skipped with a note when a
// real directory or file is in the way. Idempotent.
func manageLink(dir, name, target string) (LinkChange, error) {
	link := filepath.Join(dir, name)
	info, err := os.Lstat(link)
	switch {
	case os.IsNotExist(err):
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return LinkChange{}, err
		}
		if err := os.Symlink(target, link); err != nil {
			return LinkChange{}, err
		}
		return LinkChange{Action: LinkCreated}, nil
	case err != nil:
		return LinkChange{}, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return LinkChange{Action: LinkSkipped, Note: fmt.Sprintf("%s exists and is not a link — left alone", link)}, nil
	}
	current, err := os.Readlink(link)
	if err != nil {
		return LinkChange{}, err
	}
	if current == target {
		return LinkChange{Action: LinkUnchanged}, nil
	}
	if err := os.Remove(link); err != nil {
		return LinkChange{}, err
	}
	if err := os.Symlink(target, link); err != nil {
		return LinkChange{}, err
	}
	return LinkChange{Action: LinkRepointed, From: current}, nil
}

// SkillDir describes one harness's per-agent skills directory and the
// redundancy rule that applies to the links in it.
type SkillDir struct {
	Harness Harness
	Path    string
	// NativeScan reports whether the harness discovers the canonical store
	// on its own, making a per-agent symlink into the store redundant:
	// the harness already sees every store skill.
	NativeScan bool
}

// nativeScanHarnesses: the harnesses that read ~/.agents/skills directly.
// Claude code is the exception — a store link is its only discovery path,
// so its links are load-bearing (and a missing target breaks them).
var nativeScanHarnesses = map[Harness]bool{
	OpenCode:    true,
	Pi:          true,
	Codex:       true,
	Cursor:      true,
	Bob:         true,
	Antigravity: true,
	Grok:        true,
}

// configToggleCustoms: native scanners that toggle customs through config
// rather than the managed link. Grok's compat scanners read ~/.cursor and
// ~/.claude skills by default, so link removal is not a reliable lever.
var configToggleCustoms = map[Harness]bool{
	Grok: true,
}

// SkillDirPath returns the skills directory fleet links through for h,
// whether or not h is installed or managed. Messages use it to name a dir.
func SkillDirPath(p *paths.Paths, h Harness) string {
	return skillDirPaths(p)[h]
}

// skillDirPaths maps each harness to its per-agent skills directory.
func skillDirPaths(p *paths.Paths) map[Harness]string {
	return map[Harness]string{
		OpenCode:    p.OpenCodeSkills(),
		Pi:          p.PiSkills(),
		Codex:       p.CodexSkills(),
		Claude:      p.ClaudeSkills(),
		Cursor:      p.CursorSkills(),
		Bob:         p.BobSkills(),
		Antigravity: p.AntigravitySkills(),
		Grok:        p.GrokSkills(),
	}
}

// SkillDirs returns one SkillDir per managed harness, in the column order
// the skill ls table uses. Uninstalled and hidden harnesses are skipped:
// their dirs are not fleet's business.
func SkillDirs(p *paths.Paths) ([]SkillDir, error) {
	managed, err := Managed(p)
	if err != nil {
		return nil, err
	}
	dirs := skillDirPaths(p)
	var out []SkillDir
	for _, a := range managed {
		out = append(out, SkillDir{
			Harness:    a.Harness(),
			Path:       dirs[a.Harness()],
			NativeScan: nativeScanHarnesses[a.Harness()],
		})
	}
	return out, nil
}

// EntryClass is what fleet knows about one entry in a harness's skills dir.
type EntryClass string

const (
	// EntryRedundant: a symlink into the canonical store in a harness that
	// scans the store natively. Sync removes it.
	EntryRedundant EntryClass = "redundant"
	// EntryBroken: a symlink whose target is missing or that loops.
	EntryBroken EntryClass = "broken"
	// EntryForeign: a symlink pointing outside the canonical store — a
	// managed custom-skill link to the repo, or the user's own link.
	// Never redundant by construction; never touched.
	EntryForeign EntryClass = "foreign"
	// EntryUntracked: a real directory or file, not a symlink. Reported,
	// never touched.
	EntryUntracked EntryClass = "untracked"
	// EntryExpected: a store link in a harness that discovers through
	// links (claude code) — the skills CLI's mechanism working as
	// intended, not a finding.
	EntryExpected EntryClass = "expected"
)

// Entry is one immediate entry of a harness's skills dir.
type Entry struct {
	Harness Harness
	// Name is the entry's file name; for per-skill links, the skill name.
	Name string
	Path string
	// Class is what fleet knows about the entry.
	Class EntryClass
	// Target is the final path the symlink chain resolves to, or "" when
	// the entry is not a symlink (or its chain loops).
	Target string
	// Reason explains the classification in one line, naming the harness.
	Reason string
	// Cause is the same explanation without the harness or the entry name,
	// so a grouped report can print it once per group and list the entry
	// names under it. Empty when there is nothing to group.
	Cause string
}

// maxLinkHops caps symlink-chain resolution; past it the chain loops.
const maxLinkHops = 40

// ScanSkillDir classifies every immediate entry of one skills dir against
// the canonical store at store. Hidden (dot-prefixed) entries are skipped:
// they belong to the harness itself, not to any skill fleet manages.
// Classification is safe by construction:
// only links that provably resolve into the store in a native scanner are
// redundant; everything ambiguous stays untouched. A missing dir yields no
// entries and no error.
func ScanSkillDir(d SkillDir, store string) ([]Entry, error) {
	links, err := os.ReadDir(d.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var entries []Entry
	for _, link := range links {
		if strings.HasPrefix(link.Name(), ".") {
			// Hidden entries are the harness's own reserved namespace
			// (codex's .system skills, .DS_Store noise): never fleet-managed
			// skill links, so not classified and not reported.
			continue
		}
		e, err := classifyEntry(d, filepath.Join(d.Path, link.Name()), store)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}

// classifyEntry works out what one skills-dir entry is and what fleet may
// do about it.
func classifyEntry(d SkillDir, path, store string) (Entry, error) {
	e := Entry{Harness: d.Harness, Name: filepath.Base(path), Path: path}

	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return e, nil // raced away between ReadDir and here: nothing to say
		}
		return e, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		e.Class = EntryUntracked
		if info.IsDir() {
			e.Reason = "a real directory, not a symlink — left alone"
		} else {
			e.Reason = "a plain file, not a symlink — left alone"
		}
		e.Cause = e.Reason
		return e, nil
	}

	final, err := resolveLink(path)
	if err != nil {
		e.Class = EntryBroken
		e.Reason = "symlink loop — left alone"
		e.Cause = e.Reason
		return e, nil
	}
	e.Target = final

	switch {
	case pathInside(final, store):
		if d.NativeScan {
			e.Class = EntryRedundant
			e.Cause = "scans the canonical store natively — this link double-covers the skill"
			if !pathExists(final) {
				e.Cause += " (and its target is missing)"
			}
			e.Reason = fmt.Sprintf("%s %s", d.Harness, e.Cause)
			return e, nil
		}
		if pathExists(final) {
			e.Class = EntryExpected
			return e, nil
		}
		e.Class = EntryBroken
		e.Cause = "discovers skills only through links, but this link's target is missing"
		e.Reason = fmt.Sprintf("%s %s", d.Harness, e.Cause)
		return e, nil

	case pathExists(final):
		e.Class = EntryForeign
		if final == store {
			e.Reason = "the link points at the canonical store itself — fleet only manages per-skill links, so it is left alone"
		} else {
			e.Reason = "the symlink points outside the canonical store — fleet doesn't manage it"
		}
		e.Cause = e.Reason
		return e, nil

	default:
		e.Class = EntryBroken
		e.Reason = "the symlink target is missing"
		e.Cause = e.Reason
		return e, nil
	}
}

// resolveLink follows a chain of symlinks to its final path, resolving
// relative targets against the directory of the link they hang from. The
// final path may not exist — the caller checks. An error reports a chain
// that never settles (a loop).
func resolveLink(link string) (string, error) {
	cur := link
	for i := 0; i < maxLinkHops; i++ {
		target, err := os.Readlink(cur)
		if err != nil {
			// Not a symlink (or it vanished mid-chain): the chain ends
			// here, whether or not the final path exists.
			return cur, nil
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(cur), target)
		}
		cur = filepath.Clean(target)
	}
	return "", fmt.Errorf("symlink chain from %s does not settle within %d hops", link, maxLinkHops)
}

// pathInside reports whether path is a strict child of dir, after
// resolving symlinks in both. Lexical containment decides when the paths
// can't be evaluated (missing store or missing leaf): the skills CLI's
// links name the store literally, so a link whose written target sits in
// the store double-covers the skill even if the skill is gone.
func pathInside(path, dir string) bool {
	if paths.IsUnder(path, dir) {
		return true
	}
	evaled, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	evalDir := dir
	if evaledDir, err := filepath.EvalSymlinks(dir); err == nil {
		evalDir = evaledDir
	}
	return paths.IsUnder(evaled, evalDir)
}

// pathExists reports whether path exists, following symlinks.
func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
