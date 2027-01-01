---
title: Per-Harness Reference
description: Files touched, written shapes, limitations.
---

# Per-harness reference

Fleet targets eight harnesses. Each section states exactly which files fleet touches, what it writes, what it never touches, and where the harness's own limits show up. Vocabulary follows [GLOSSARY.md](https://github.com/zzacong/fleet/blob/main/GLOSSARY.md): the canonical store is `~/.agents/skills`, customs live in the tracked collection dirs (the `skillsDirs` list) and the fleet-home fallback `~/.config/fleet/skills`, the state file is fleet's source of truth, and sync projects that state into each harness's config.

## Overview

| Harness             | Detected by                                  | Config fleet writes                 | Canonical-store disable mechanism          | Custom skills reach it via                    | Custom toggle       |
| ------------------- | -------------------------------------------- | ----------------------------------- | ------------------------------------------ | --------------------------------------------- | ------------------- |
| OpenCode            | `~/.config/opencode`                         | `~/.config/opencode/opencode.jsonc` | `skill.use` hard-deny policy               | managed link into `~/.config/opencode/skills` | managed link        |
| Pi                  | `~/.pi`                                      | `~/.pi/agent/settings.json`         | force-exclude entry in the `skills` array  | managed link into `~/.pi/agent/skills`        | managed link        |
| Codex               | `~/.codex`                                   | `~/.codex/config.toml`              | `[[skills.config]]` with `enabled = false` | managed link into `~/.codex/skills`           | managed link        |
| Claude Code         | `~/.claude`                                  | `~/.claude/settings.json`           | `skillOverrides: {"<name>": "off"}`        | managed link into `~/.claude/skills`          | `skillOverrides`    |
| Grok Build (Cursor) | `~/.cursor`                                  | none                                | none (no-op)                               | managed link into `~/.cursor/skills`          | managed link        |
| IBM Bob             | `~/.bob`                                     | none                                | none (no-op)                               | managed link into `~/.bob/skills`             | managed link        |
| Antigravity         | `~/.gemini/antigravity*`, `~/.gemini/config` | `~/.gemini/config/skills.json`      | top-level `exclude` name                   | managed link into `~/.gemini/config/skills`   | managed link        |
| Grok Build TUI      | `~/.grok`                                    | `~/.grok/config.toml`               | `[skills] disabled` name                   | managed link into `~/.grok/skills`            | `[skills] disabled` |

A harness counts as installed when its config directory exists (Antigravity is a union of its App, IDE, CLI, and shared config signals) — the same probe the `skills` CLI uses. Commands act only on managed harnesses: installed ones you have not hidden with `fleet harness hide`. `fleet harness ls` shows all eight with their installed state, hidden mark, config directory, and whether fleet can write a per-skill off switch into their config.

What fleet never touches, for every harness:

- the canonical store: skills are never moved, renamed, or edited, and disabling never touches their files
- the skills CLI lockfile (`~/.agents/.skill-lock.json`): read-only, always
- skill frontmatter: no `disable-model-invocation` or similar cross-harness levers, ever
- config content fleet doesn't own: comments, unknown keys, formatting, and rules fleet didn't write are preserved or flagged, never silently changed

Every harness reaches custom skills through one managed link per skill in its own skills directory, pointing at the skill directory in its custom home. Those directories also get redundant-link removal on harnesses that scan the canonical store natively. Sync never removes tracked-collection or fallback links. Details below.

The custom toggle column is the source-aware rule. On OpenCode, Codex, Pi, Grok Build (Cursor), IBM Bob, and Antigravity, which link skills and scan the canonical store natively, a custom skill's managed link is its enable/disable lever. A canonical-store skill has no link there and keeps that harness's own config lever where one exists. Claude Code toggles every skill through `skillOverrides` because it does not scan the canonical store; Grok Build TUI also toggles every skill through `[skills] disabled` because its compatibility scanners read Cursor and Claude skill directories, so removing only its own link would not reliably hide a custom.

## OpenCode

**File:** `~/.config/opencode/opencode.jsonc` (JSONC — comments allowed).

**What a canonical-store disable writes.** A hard-deny statement in the top-level `policies` array:

```jsonc
"policies": [{ "action": "skill.use", "resource": "tdd", "effect": "deny" }]
```

Policies are binary (`allow` / `deny`), never prompt, and only tighten what permissions allow. A matching deny hides the skill from the catalog and rejects the tool call even over an `ask` or a saved "Allow always". When several statements match, the last one wins, so fleet appends its deny last. `tool.use` policies, such as `shell:git push *`, are left alone: fleet only manages skills.

**Legacy shapes migrate on write.** Older configs disable skills through V1 `permission.skill` (a string shorthand or a pattern → effect map) or V2 `permissions` rules (`{action, resource, effect}`). Fleet still reads both, so an unmigrated file reports its real state. When fleet next writes a skill, it moves that skill's exact legacy deny into `policies`; the state does not change, but the deny becomes hard. Entries policies cannot express stay where they are — `ask`, an `allow`, a pattern or blanket deny, and rules for tools other than skills — because a policy `allow` only lifts another policy `deny` and never grants access. Legacy denies outside fleet's write set are flagged and left alone.

**Enable** removes fleet's exact `skill.use` deny and any legacy exact deny for the skill. Pattern rules and blanket denies that still disable it are flagged and left alone.

**Custom skills** get a managed link in `~/.config/opencode/skills` pointing inside the adopt destination. OpenCode links skills and scans the canonical store natively, so that link is the custom's toggle: `off` removes it and `on` recreates it, and no policy is written for a custom. A canonical-store skill has no link and keeps the policy lever above.

**Never touched:** comments, unknown keys, formatting, and deny rules fleet didn't write (they surface as flags in sync's output), including `permission`/`permissions` entries that cannot move to `policies`. In `~/.config/opencode/skills`, only fleet's managed custom links and redundant store links are handled: links into the canonical store are redundant (OpenCode scans the store natively) and sync removes them, real directories and foreign links stay, and tracked-collection or fallback links are never removed.

**Limitation:** OpenCode has no live reload. Toggles take effect on the next session; the TUI says so after every apply. The policies surface moves fast — config discovery and skill-ID resolution are still in flux upstream, so the adapter is re-probed on each bump. Skill directory names equal frontmatter names so one policy targets the skill under either ID scheme.

## Pi

**File:** `~/.pi/agent/settings.json` (strict JSON — no comments).

**What a canonical-store disable writes.** A force-exclude entry appended to the `skills` array, in the exact form `pi config` itself produces — a path relative to `~/.agents`:

```json
{
  "model": "pi-main",
  "skills": ["-skills/tdd/SKILL.md"]
}
```

**Enable** removes fleet's exact entries. The bare `!<glob>` exclusion form is recognized when reading (it does disable skills) but fleet never writes it, and a glob that still excludes a skill is flagged, not touched. Plain path entries in the array only add discovery sources; they never disable anything.

**Custom skills** get a managed link in `~/.pi/agent/skills` pointing inside the adopt destination. Pi links skills and scans the canonical store natively, so that link is the custom's toggle: `off` removes it and `on` recreates it. No path entry and no force-exclude is written for a custom, which is what fixes the old bug where a custom skill sat outside the roots Pi's force-exclude matches.

**Never touched:** unknown keys and formatting (the read-modify-write parses strictly and preserves both), glob exclusions, and the `~/.pi/agent/skills` directory's own contents beyond managed custom links and redundant-link removal (tracked-collection / fallback links never removed).

**Limitations:** the global file only — Pi's project settings cannot reach user-scope skills. The exclusion mechanism is code-verified against Pi (earendil-works/pi v0.84.4), not execution-tested; Pi releases near-daily, and sync fixes any drift the next time it runs.

## Codex

**File:** `~/.codex/config.toml` (TOML — comments and unknown keys allowed).

**What a canonical-store disable writes.** A `[[skills.config]]` table appended to the file:

```toml
[[skills.config]]
name = "tdd"
enabled = false
```

An existing fleet-shape block is flipped in place (`enabled = true` becomes `false`, trailing comment intact). Codex lets later entries override earlier ones, which is why fleet's entry goes last.

**Enable** removes fleet's blocks (simple `name`-selected tables). Blocks fleet doesn't recognize — `path` selectors, extra keys, multi-line values — are flagged and left exactly as they are. Codex ignores unknown keys at runtime, so nothing fleet leaves behind changes behavior.

**Custom skills** get a managed link in `~/.codex/skills` pointing inside the adopt destination. Codex links skills and scans the canonical store natively, so that link is the custom's toggle: `off` removes it and `on` recreates it, and no `[[skills.config]]` block is written for a custom. A canonical-store skill has no link and keeps the config lever above. Links there into the store are redundant and sync removes them, but tracked-collection / fallback links are never removed.

**Never touched:** every line outside fleet's own `[[skills.config]]` blocks passes through byte for byte — TOML has no comment-preserving encoder, so fleet edits at the line level instead of re-encoding the file.

## Claude Code

**File:** `~/.claude/settings.json` (strict JSON — no comments).

**What a disable writes.** An entry in `skillOverrides`:

```json
{
  "skillOverrides": { "tdd": "off" }
}
```

The object is created when missing and dropped when the last entry leaves. **Enable** removes the `"off"` entry. Other values (Claude Code's own, like `"user-invocable-only"`) are not disables and stay untouched.

**Discovery goes through links.** Claude is not a native canonical-store reader: a skill reaches it only through a symlink (or directory) named after the skill in `~/.claude/skills`. Without one the skill's state is `absent`, the `ls` column shows `-`, and there is nothing for Claude Code to load.

The skills CLI's own store links in `~/.claude/skills` are load-bearing (they are Claude Code's only path to installed skills), so they are never treated as redundant — only a link whose target is missing is reported, as a broken symlink.

**Custom skills** get a managed link pointing inside the adopt destination, the same mechanism every harness uses. Claude Code is the exception to the link-toggle rule: it links skills but does not scan the canonical store, so its link is discovery only and both custom and canonical skills toggle through `skillOverrides`.

## Grok Build (Cursor)

Cursor was renamed **Grok Build** on November 30, 2026. The desktop app kept its config directory, so fleet's harness ID stays `cursor` and its paths are unchanged; the Terminal UI is a separate harness below.

**Config written:** none. Grok Build reads `~/.agents/skills` natively (documented) and has no config-level per-skill disable. The only documented lever, the `disable-model-invocation` frontmatter flag, would cross-talk with Pi and Claude Code, so per-skill disable for the desktop app is out of scope. A stored skill therefore reads as `on` and toggles for it are explicit no-ops; the TUI marks the column `gb!`.

**Custom skills** get a managed link in `~/.cursor/skills` pointing inside the adopt destination (symlinks supported since IDE 2.5 / CLI 2026.02.27). That link is the desktop app's only path to a custom, so it is also the toggle: `fleet skill off <custom>` removes it (Grok Build then reports the custom `absent`), `fleet skill on <custom>` restores it, and sync never recreates a hidden link.

**Never touched:** any `~/.cursor` config file, ever. Redundant store links in `~/.cursor/skills` are removed by sync, since Grok Build scans the canonical store natively.

## IBM Bob

**Config written:** none. Bob reads `~/.agents/skills` natively — verified empirically on this machine; the docs only mention `~/.bob/skills` (and have an open bug about global skills, #288). No per-skill disable mechanism is documented or verified, so a stored skill reads as `on`, toggles for it are explicit no-ops, and the column is marked `bob!`. Doctor surfaces the discovery picture if Bob's global-skill behavior ever changes.

**Custom skills** get a managed link in `~/.bob/skills` pointing inside the adopt destination — customs live outside what Bob scans, so the link is Bob's only path to them. As with Cursor, that link is the toggle: `fleet skill off <custom>` removes it and `fleet skill on <custom>` restores it.

**Redundant links here are a judgment call:** the `skills` CLI auto-creates store links in `~/.bob/skills`, which double-cover skills Bob already sees through the canonical store. Sync removes those (a user decision, locked in the spec) while managed custom-home links for custom skills stay — they point outside the store, so they are never classified as redundant. A disabled custom's link is removed by sync instead.

## Antigravity

**Detected by:** any of `~/.gemini/antigravity` (App), `~/.gemini/antigravity-ide`, `~/.gemini/antigravity-cli`, `~/.gemini/config`, or its shared signals `~/.gemini/config/skills` and `~/.gemini/config/config.json`. `~/.gemini` or `~/.gemini/skills` alone is Gemini CLI, not Antigravity. One adapter covers all three surfaces because they share `~/.gemini/config`.

**File:** `~/.gemini/config/skills.json` (strict JSON — comments are rejected).

**What a canonical-store disable writes.** The skill name in the manifest's top-level `exclude` array:

```json
{ "exclude": ["tdd"] }
```

The file is created only when a disable needs writing. **Enable** removes exact-name strings for the skill and drops the `exclude` key once the array is empty. Existing `entries`, `inherits`, unknown keys, key order, and formatting survive untouched.

**Custom skills** get a managed link in `~/.gemini/config/skills` — the one personal skills directory the App, IDE, and CLI all read — pointing inside the adopt destination. Antigravity scans `~/.agents/skills` natively, so customs reach it only through that link and the link is the custom's toggle: `off` removes it, `on` recreates it, and `ls` reports the custom `absent` while missing.

**Never touched:** `~/.gemini/skills`, `~/.gemini/antigravity-cli/skills`, any workspace `.agents` directory, and any config content fleet doesn't own. Redundant store links in `~/.gemini/config/skills` are removed by sync because Antigravity scans the canonical store natively.

**Limitations:** the Antigravity CLI's extra directories (`~/.gemini/antigravity-cli/skills` and `~/.gemini/skills`) take priority over shared paths, and manifest `exclude` lists cannot hide skills there. Fleet never reads or writes those directories. Top-level `exclude` matches exact names (no wildcards); exclusions inside an `entries` object are not global disables and are left untouched.

## Grok Build TUI

**Detected by:** `~/.grok`.

**File:** `~/.grok/config.toml` (TOML — comments and unknown keys allowed).

**What a disable writes.** A name in the `[skills]` table's `disabled` array:

```toml
[skills]
disabled = ["tdd"]
```

The whole user config is otherwise preserved; other keys in `[skills]` (`paths`, `ignore`) and other tables stay byte for byte. **Enable** removes exact names and drops the `disabled` line when the array empties, removing the `[skills]` table too if nothing else remains. Fleet only edits a single-line string array; a multi-line or non-string `disabled` is still read as disabled but flagged, never reformatted.

**Custom skills** get a managed link in `~/.grok/skills`, pointing inside the adopt destination. Unlike the other native scanners, Grok Build TUI toggles customs through `[skills] disabled` rather than by removing the link: its default compatibility scanners also read `~/.cursor/skills` and `~/.claude/skills`, so a custom skill disabled only by unlinking `~/.grok/skills` would remain visible there. The link stays in place as discovery only.

**Never touched:** `[skills] ignore` (path exclusions are flagged, not edited), `[skills] paths`, `[compat.*]` settings, and every config line outside fleet's `disabled` array. Redundant store links in `~/.grok/skills` are removed by sync, since the TUI scans `~/.agents/skills` natively.

**Limitations:** the TUI also reads `~/.agents/skills` and plugin skills; fleet disables skills by name, so a plugin skill with the same name as a disabled skill can be affected. `ignore` hides paths completely and is not part of fleet's state.

## States across harnesses

`fleet skill ls` and `--json` report one of three states per skill and harness:

- `on` — the harness discovers the skill and nothing disables it
- `off` — the harness discovers the skill but its config disables it
- `absent` — the harness cannot discover the skill at all (Claude Code with no link; a native-scanning link-toggle harness — OpenCode, Codex, Pi, Grok Build (Cursor), IBM Bob, or Antigravity — for a custom skill whose managed link was removed); the table shows `-`

On a native-scanning link-toggle harness a custom skill never reports `off`: its managed link is the only path, so it reads `on` when linked and `absent` when removed. A canonical-store skill there can still read `off` from the harness's own config. Claude Code reports `on`/`off` from `skillOverrides` for every skill, and Grok Build TUI reports `on`/`off` from `[skills] disabled` for every skill. The `absent` reading is only correct when the state records the disable — `fleet skill doctor` reports drift when a custom is enabled (or disabled) in the state but its managed link disagrees, and the next sync resolves it.
