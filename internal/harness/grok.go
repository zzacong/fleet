package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/BurntSushi/toml"
	"github.com/zzacong/fleet/internal/paths"
)

// Grok reads ~/.grok/config.toml for the Grok Build TUI. The TUI scans
// ~/.agents/skills natively and takes custom skills through ~/.grok/skills;
// its [skills] disabled list disables any skill by name. It also scans
// ~/.cursor/skills and ~/.claude/skills by default, so the managed custom
// link alone is not a reliable off switch there; the config lever covers
// customs and canonical skills alike.
type GrokAdapter struct {
	home *paths.Paths
}

// NewGrok builds the Grok Build TUI adapter under an injected home root.
func NewGrok(p *paths.Paths) *GrokAdapter { return &GrokAdapter{home: p} }

// Harness implements Adapter.
func (a *GrokAdapter) Harness() Harness { return Grok }

// Installed implements Adapter.
func (a *GrokAdapter) Installed() bool { return isDir(a.home.GrokDir()) }

// Dir implements Adapter.
func (a *GrokAdapter) Dir() string { return a.home.GrokDir() }

// Read implements Adapter.
func (a *GrokAdapter) Read(names []string) (ReadResult, error) {
	res := ReadResult{States: onForAll(names)}
	res.Linked = linkedNames(a.home.GrokSkills(), names)

	body, err := os.ReadFile(a.home.GrokConfig())
	if err != nil {
		if os.IsNotExist(err) {
			return res, nil
		}
		return ReadResult{}, err
	}
	disabled, _, err := grokConfigLists(body)
	if err != nil {
		return ReadResult{}, fmt.Errorf("parse %s: %w", filepath.Base(a.home.GrokConfig()), err)
	}

	off := map[string]bool{}
	for _, name := range disabled {
		off[name] = true
	}
	for _, name := range names {
		if off[name] {
			res.States[name] = StateOff
		}
	}
	seen := map[string]bool{}
	for _, name := range disabled {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		res.Disables = append(res.Disables, name)
	}
	sort.Strings(res.Disables)

	// Only a single-line string array is the shape the write side edits.
	doc := grokParseDoc(string(body))
	if doc.editable {
		for _, tok := range doc.tokens {
			if tok.name == "" || !seen[tok.name] {
				continue
			}
			if !containsString(res.ExactDisables, tok.name) {
				res.ExactDisables = append(res.ExactDisables, tok.name)
			}
		}
	}
	sort.Strings(res.ExactDisables)
	return res, nil
}

type grokConfigShape struct {
	Skills struct {
		Disabled []string `toml:"disabled"`
		Ignore   []string `toml:"ignore"`
	} `toml:"skills"`
}

// grokConfigLists reads the [skills] fields fleet models. A missing or
// empty file yields empty lists.
func grokConfigLists(body []byte) (disabled, ignore []string, err error) {
	if len(body) == 0 {
		return nil, nil, nil
	}
	var cfg grokConfigShape
	if _, err := toml.Decode(string(body), &cfg); err != nil {
		return nil, nil, err
	}
	return cfg.Skills.Disabled, cfg.Skills.Ignore, nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
