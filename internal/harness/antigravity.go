package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/zzacong/fleet/internal/jsonc"
	"github.com/zzacong/fleet/internal/paths"
)

// Antigravity (App, IDE, CLI) reads ~/.agents/skills natively and personal
// skills from ~/.gemini/config/skills, which is the one location all three
// surfaces share. Per-skill disables live in the top-level `exclude` array
// of ~/.gemini/config/skills.json. The CLI also scans two higher-priority
// skill dirs that manifest excludes cannot hide; fleet never writes there.
type AntigravityAdapter struct {
	home *paths.Paths
}

// NewAntigravity builds the Antigravity adapter under an injected home root.
func NewAntigravity(p *paths.Paths) *AntigravityAdapter {
	return &AntigravityAdapter{home: p}
}

// Harness implements Adapter.
func (a *AntigravityAdapter) Harness() Harness { return Antigravity }

// Installed implements Adapter: any surface dir or the shared config
// signals counts; ~/.gemini alone does not, since Gemini CLI owns it too.
func (a *AntigravityAdapter) Installed() bool {
	return isDir(a.home.AntigravityAppDir()) ||
		isDir(a.home.AntigravityIDEDir()) ||
		isDir(a.home.AntigravityCLIDir()) ||
		isDir(a.home.AntigravityConfigDir()) ||
		isDir(a.home.AntigravitySkills()) ||
		isFile(a.home.AntigravityConfigFile())
}

// Dir implements Adapter: the shared config root when it exists, else the
// first surface dir that made the harness installed.
func (a *AntigravityAdapter) Dir() string {
	for _, dir := range []string{
		a.home.AntigravityConfigDir(),
		a.home.AntigravityAppDir(),
		a.home.AntigravityIDEDir(),
		a.home.AntigravityCLIDir(),
	} {
		if isDir(dir) {
			return dir
		}
	}
	return a.home.AntigravityConfigDir()
}

// Read implements Adapter.
func (a *AntigravityAdapter) Read(names []string) (ReadResult, error) {
	res := ReadResult{States: onForAll(names)}
	res.Linked = linkedNames(a.home.AntigravitySkills(), names)

	cfg, err := loadAntigravityManifest(a.home.AntigravityManifest())
	if err != nil {
		return ReadResult{}, err
	}

	excluded := map[string]bool{}
	if cfg.exclude != nil {
		for i := 0; i < cfg.exclude.Len(); i++ {
			name, ok := cfg.exclude.StringItem(i)
			if !ok {
				return ReadResult{}, fmt.Errorf("%s: \"exclude\" must contain only strings", filepath.Base(a.home.AntigravityManifest()))
			}
			excluded[name] = true
		}
	}
	for _, name := range names {
		if excluded[name] {
			res.States[name] = StateOff
		}
	}
	for name := range excluded {
		res.Disables = append(res.Disables, name)
	}
	sort.Strings(res.Disables)
	res.ExactDisables = append([]string(nil), res.Disables...)
	return res, nil
}

// loadAntigravityManifest reads skills.json strictly, requiring a JSON
// object root and an array under top-level exclude when the key is present.
func loadAntigravityManifest(path string) (*antigravityManifest, error) {
	src, err := readConfig(path)
	if err != nil {
		return nil, err
	}
	doc, err := parseStrictJSONConfig(src)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	root := doc.RootObject()
	if root == nil {
		return nil, fmt.Errorf("%s must contain a JSON object", filepath.Base(path))
	}
	exclude := root.Array("exclude")
	if root.Has("exclude") && exclude == nil {
		return nil, fmt.Errorf("%s: \"exclude\" must be an array", filepath.Base(path))
	}
	return &antigravityManifest{src: src, doc: doc, root: root, exclude: exclude}, nil
}

type antigravityManifest struct {
	src     string
	doc     *jsonc.Document
	root    *jsonc.Object
	exclude *jsonc.Array
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
