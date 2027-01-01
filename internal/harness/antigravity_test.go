package harness

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zzacong/fleet/internal/paths"
)

func runAntigravityProject(t *testing.T, home, fixture string, writes []SkillWrite) (WriteReport, string) {
	t.Helper()
	p := paths.New(home)
	if fixture != "" {
		if err := os.MkdirAll(filepath.Dir(p.AntigravityManifest()), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p.AntigravityManifest(), []byte(fixture), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := NewAntigravity(p).Project(writes)
	if err != nil {
		t.Fatalf("Project() error = %v", err)
	}
	body, err := os.ReadFile(p.AntigravityManifest())
	if err != nil {
		t.Fatal(err)
	}
	return rep, string(body)
}

func TestAntigravityInstalledByAnySurfaceOrSharedSignal(t *testing.T) {
	signals := map[string]func(*paths.Paths) string{
		"app":    func(p *paths.Paths) string { return p.AntigravityAppDir() },
		"ide":    func(p *paths.Paths) string { return p.AntigravityIDEDir() },
		"cli":    func(p *paths.Paths) string { return p.AntigravityCLIDir() },
		"skills": func(p *paths.Paths) string { return p.AntigravitySkills() },
		"config": func(p *paths.Paths) string { return p.AntigravityConfigFile() },
	}
	for name, pathOf := range signals {
		t.Run(name, func(t *testing.T) {
			p := paths.New(filepath.Join(t.TempDir(), "home"))
			path := pathOf(p)
			if name == "config" {
				writeConfig(t, path, "{}")
			} else if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			if !NewAntigravity(p).Installed() {
				t.Errorf("Installed() = false with %s present", path)
			}
		})
	}

	// ~/.gemini alone (Gemini CLI's dirs) must not detect Antigravity.
	p := paths.New(filepath.Join(t.TempDir(), "home"))
	if err := os.MkdirAll(filepath.Join(p.Home, ".gemini", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if NewAntigravity(p).Installed() {
		t.Error("Installed() = true from ~/.gemini/skills (Gemini CLI, not Antigravity)")
	}
}

func TestAntigravityReadsExcludeAndReportsLinks(t *testing.T) {
	p := paths.New(filepath.Join(t.TempDir(), "home"))
	writeConfig(t, p.AntigravityManifest(), `{"exclude": ["tdd"]}`)
	symlink(t, filepath.Join(p.Home, "custom", "my-notes"), filepath.Join(p.AntigravitySkills(), "my-notes"))

	res, err := NewAntigravity(p).Read([]string{"tdd", "git-helper", "my-notes"})
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	want := map[string]State{"tdd": StateOff, "git-helper": StateOn, "my-notes": StateOn}
	if !reflect.DeepEqual(res.States, want) {
		t.Errorf("States = %v, want %v", res.States, want)
	}
	if !reflect.DeepEqual(res.Linked, []string{"my-notes"}) {
		t.Errorf("Linked = %v, want [my-notes]", res.Linked)
	}
	if !reflect.DeepEqual(res.Disables, []string{"tdd"}) || !reflect.DeepEqual(res.ExactDisables, []string{"tdd"}) {
		t.Errorf("Disables/ExactDisables = %v/%v, want [tdd]", res.Disables, res.ExactDisables)
	}
}

func TestAntigravityMalformedManifestIsAnError(t *testing.T) {
	p := paths.New(filepath.Join(t.TempDir(), "home"))
	writeConfig(t, p.AntigravityManifest(), `{"exclude":`)
	if _, err := NewAntigravity(p).Read([]string{"tdd"}); err == nil {
		t.Fatal("Read() on malformed skills.json should fail")
	}
	writeConfig(t, p.AntigravityManifest(), `{"exclude": "tdd"}`)
	if _, err := NewAntigravity(p).Read([]string{"tdd"}); err == nil {
		t.Fatal("Read() accepted non-array exclude")
	}
}

func TestAntigravityProjectCreatesMissingManifest(t *testing.T) {
	rep, got := runAntigravityProject(t, filepath.Join(t.TempDir(), "home"), "",
		[]SkillWrite{{Name: "tdd", State: StateOff}})
	want := `{"exclude": ["tdd"]}` + "\n"
	if got != want {
		t.Errorf("manifest = %q, want %q", got, want)
	}
	wantChanges := []Change{{Skill: "tdd", From: StateOn, To: StateOff}}
	if !reflect.DeepEqual(rep.Changed, wantChanges) {
		t.Errorf("Changed = %v, want %v", rep.Changed, wantChanges)
	}
	if len(rep.Flags) != 0 {
		t.Errorf("Flags = %v, want none", rep.Flags)
	}
}

func TestAntigravityProjectPreservesManifestShape(t *testing.T) {
	fixture := `{
  "entries": [
    { "path": "/team/skills", "exclude": ["not-this-one"] }
  ],
  "inherits": [],
  "exclude": [
    "git-helper"
  ],
  "future": { "keep": true }
}`
	want := `{
  "entries": [
    { "path": "/team/skills", "exclude": ["not-this-one"] }
  ],
  "inherits": [],
  "exclude": [
    "git-helper",
    "tdd"
  ],
  "future": { "keep": true }
}`

	rep, got := runAntigravityProject(t, filepath.Join(t.TempDir(), "home"), fixture,
		[]SkillWrite{{Name: "git-helper", State: StateOff}, {Name: "tdd", State: StateOff}})
	if got != want {
		t.Errorf("manifest =\n%s\nwant\n%s", got, want)
	}
	wantChanges := []Change{{Skill: "tdd", From: StateOn, To: StateOff}}
	if !reflect.DeepEqual(rep.Changed, wantChanges) {
		t.Errorf("Changed = %v, want %v", rep.Changed, wantChanges)
	}
	if len(rep.Flags) != 0 {
		t.Errorf("Flags = %v, want none", rep.Flags)
	}
}

func TestAntigravityProjectEnableRemovesExcludeAndDropsEmptyKey(t *testing.T) {
	fixture := `{"model": "keep", "exclude": ["tdd"]}`
	want := `{"model": "keep"}`

	rep, got := runAntigravityProject(t, filepath.Join(t.TempDir(), "home"), fixture,
		[]SkillWrite{{Name: "tdd", State: StateOn}})
	if got != want {
		t.Errorf("manifest = %s, want %s", got, want)
	}
	wantChanges := []Change{{Skill: "tdd", From: StateOff, To: StateOn}}
	if !reflect.DeepEqual(rep.Changed, wantChanges) {
		t.Errorf("Changed = %v, want %v", rep.Changed, wantChanges)
	}
}

func TestAntigravityProjectFlagsUntrackedExclude(t *testing.T) {
	fixture := `{"exclude": ["manual-skill"]}`
	rep, got := runAntigravityProject(t, filepath.Join(t.TempDir(), "home"), fixture,
		[]SkillWrite{{Name: "tdd", State: StateOff}})
	want := `{"exclude": ["manual-skill", "tdd"]}`
	if got != want {
		t.Errorf("manifest = %s, want %s", got, want)
	}
	wantFlags := []Flag{{Skill: "manual-skill", Message: "disabled in config but not tracked by fleet's state — left alone"}}
	if !reflect.DeepEqual(rep.Flags, wantFlags) {
		t.Errorf("Flags = %v, want %v", rep.Flags, wantFlags)
	}
}

func TestAntigravityProjectRejectsCommentsAndNoOpsDoNotCreateFile(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	p := paths.New(home)
	if _, err := NewAntigravity(p).Project(nil); err != nil {
		t.Fatalf("Project(nil) error = %v", err)
	}
	if _, err := os.Stat(p.AntigravityManifest()); !os.IsNotExist(err) {
		t.Errorf("manifest created by a no-op sync: %v", err)
	}
	writeConfig(t, p.AntigravityManifest(), "{ // comment\n}")
	if _, err := NewAntigravity(p).Project([]SkillWrite{{Name: "tdd", State: StateOff}}); err == nil || !strings.Contains(err.Error(), "strict") {
		t.Fatalf("Project() error = %v, want strict JSON comment rejection", err)
	}
}
