package harness

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/zzacong/fleet/internal/paths"
)

func runGrokProject(t *testing.T, home, fixture string, writes []SkillWrite) (WriteReport, string) {
	t.Helper()
	p := paths.New(home)
	if fixture != "" {
		if err := os.MkdirAll(filepath.Dir(p.GrokConfig()), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p.GrokConfig(), []byte(fixture), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := NewGrok(p).Project(writes)
	if err != nil {
		t.Fatalf("Project() error = %v", err)
	}
	body, err := os.ReadFile(p.GrokConfig())
	if err != nil {
		t.Fatal(err)
	}
	return rep, string(body)
}

func TestGrokDetectsConfigDirAndReadsDisabled(t *testing.T) {
	p := paths.New(filepath.Join(t.TempDir(), "home"))
	if NewGrok(p).Installed() {
		t.Fatal("Installed() = true with no ~/.grok")
	}
	writeConfig(t, p.GrokConfig(), `model = "grok"

[skills]
paths = ["~/team-skills"]
disabled = ["tdd", "deploy"]

[compat.cursor]
skills = true
`)
	symlink(t, filepath.Join(p.Home, "custom", "my-notes"), filepath.Join(p.GrokSkills(), "my-notes"))
	if !NewGrok(p).Installed() {
		t.Fatal("Installed() = false with ~/.grok present")
	}

	res, err := NewGrok(p).Read([]string{"tdd", "git-helper", "my-notes"})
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
	if !reflect.DeepEqual(res.Disables, []string{"deploy", "tdd"}) {
		t.Errorf("Disables = %v, want [deploy tdd]", res.Disables)
	}
	if !reflect.DeepEqual(res.ExactDisables, []string{"deploy", "tdd"}) {
		t.Errorf("ExactDisables = %v, want [deploy tdd]", res.ExactDisables)
	}
}

func TestGrokMalformedConfigIsAnError(t *testing.T) {
	p := paths.New(filepath.Join(t.TempDir(), "home"))
	writeConfig(t, p.GrokConfig(), "[skills\n")
	if _, err := NewGrok(p).Read([]string{"tdd"}); err == nil {
		t.Fatal("Read() on malformed config.toml should fail")
	}
}

func TestGrokProjectCreatesMissingConfig(t *testing.T) {
	rep, got := runGrokProject(t, filepath.Join(t.TempDir(), "home"), "",
		[]SkillWrite{{Name: "tdd", State: StateOff}})
	want := "[skills]\ndisabled = [\"tdd\"]\n"
	if got != want {
		t.Errorf("config = %q, want %q", got, want)
	}
	wantChanges := []Change{{Skill: "tdd", From: StateOn, To: StateOff}}
	if !reflect.DeepEqual(rep.Changed, wantChanges) {
		t.Errorf("Changed = %v, want %v", rep.Changed, wantChanges)
	}
	if len(rep.Flags) != 0 {
		t.Errorf("Flags = %v, want none", rep.Flags)
	}
}

func TestGrokProjectAppendsDisabledToExistingSkillsTable(t *testing.T) {
	fixture := `# my config
model = "grok"

[skills]
paths = ["~/team-skills"] # keep
ignore = ["~/team-skills/wip"]

[compat.cursor]
skills = true
`
	want := `# my config
model = "grok"

[skills]
disabled = ["tdd"]
paths = ["~/team-skills"] # keep
ignore = ["~/team-skills/wip"]

[compat.cursor]
skills = true
`
	rep, got := runGrokProject(t, filepath.Join(t.TempDir(), "home"), fixture,
		[]SkillWrite{{Name: "tdd", State: StateOff}})
	if got != want {
		t.Errorf("config =\n%s\nwant\n%s", got, want)
	}
	if len(rep.Changed) != 1 || rep.Changed[0].To != StateOff {
		t.Errorf("Changed = %v, want one flip to off", rep.Changed)
	}
	// ignore hides paths fleet doesn't manage; it is flagged once.
	wantFlags := []Flag{{Message: "skills.ignore hides paths fleet doesn't manage — left alone"}}
	if !reflect.DeepEqual(rep.Flags, wantFlags) {
		t.Errorf("Flags = %v, want %v", rep.Flags, wantFlags)
	}
}

func TestGrokProjectAppendsSkillsTableToConfigWithoutOne(t *testing.T) {
	fixture := "# grok\nmodel = \"grok\"\n"
	want := "# grok\nmodel = \"grok\"\n\n[skills]\ndisabled = [\"tdd\"]\n"
	if _, got := runGrokProject(t, filepath.Join(t.TempDir(), "home"), fixture,
		[]SkillWrite{{Name: "tdd", State: StateOff}}); got != want {
		t.Errorf("config =\n%q\nwant\n%q", got, want)
	}
}

func TestGrokProjectAddsToExistingDisabledArray(t *testing.T) {
	fixture := `[skills]
disabled = ['git-helper'] # existing
`
	want := `[skills]
disabled = ['git-helper', "tdd"] # existing
`
	rep, got := runGrokProject(t, filepath.Join(t.TempDir(), "home"), fixture,
		[]SkillWrite{{Name: "git-helper", State: StateOff}, {Name: "tdd", State: StateOff}})
	if got != want {
		t.Errorf("config =\n%q\nwant\n%q", got, want)
	}
	wantChanges := []Change{{Skill: "tdd", From: StateOn, To: StateOff}}
	if !reflect.DeepEqual(rep.Changed, wantChanges) {
		t.Errorf("Changed = %v, want %v", rep.Changed, wantChanges)
	}
}

func TestGrokProjectEnableRemovesNameAndEmptyTable(t *testing.T) {
	fixture := `[skills]
disabled = ["tdd"] # fleet
`
	want := ""
	rep, got := runGrokProject(t, filepath.Join(t.TempDir(), "home"), fixture,
		[]SkillWrite{{Name: "tdd", State: StateOn}})
	// The file had content, so removing everything leaves the trailing
	// newline's empty remainder rather than deleting the file.
	if got != want {
		t.Errorf("config = %q, want %q", got, want)
	}
	wantChanges := []Change{{Skill: "tdd", From: StateOff, To: StateOn}}
	if !reflect.DeepEqual(rep.Changed, wantChanges) {
		t.Errorf("Changed = %v, want %v", rep.Changed, wantChanges)
	}
}

func TestGrokProjectEnableKeepsOtherSkillsAndTable(t *testing.T) {
	fixture := `[skills]
paths = ["~/x"]
disabled = ["tdd", "git-helper"]
`
	want := `[skills]
paths = ["~/x"]
disabled = ["git-helper"]
`
	if _, got := runGrokProject(t, filepath.Join(t.TempDir(), "home"), fixture,
		[]SkillWrite{{Name: "tdd", State: StateOn}, {Name: "git-helper", State: StateOff}}); got != want {
		t.Errorf("config =\n%q\nwant\n%q", got, want)
	}
}

func TestGrokProjectFlagsManualAndMultilineDisabled(t *testing.T) {
	fixture := `[skills]
disabled = [
  "manual-skill",
]
`
	rep, got := runGrokProject(t, filepath.Join(t.TempDir(), "home"), fixture,
		[]SkillWrite{{Name: "tdd", State: StateOff}})
	if got != fixture {
		t.Errorf("config =\n%q\nwant untouched\n%q", got, fixture)
	}
	wantFlags := []Flag{
		{Skill: "tdd", Message: "skills.disabled uses a shape fleet doesn't manage — left alone"},
		{Skill: "manual-skill", Message: "disabled in config but not tracked by fleet's state — left alone"},
	}
	if !reflect.DeepEqual(rep.Flags, wantFlags) {
		t.Errorf("Flags = %v, want %v", rep.Flags, wantFlags)
	}

	// Reading still sees the multiline disable, but it isn't exact-removable.
	res, err := NewGrok(paths.New(filepath.Join(t.TempDir(), "home"))).Read(nil)
	if err != nil {
		t.Fatalf("Read(nil) error = %v", err)
	}
	if res.Disables != nil {
		t.Errorf("Read(nil).Disables = %v, want none on empty home", res.Disables)
	}

	home := filepath.Join(t.TempDir(), "home")
	p := paths.New(home)
	writeConfig(t, p.GrokConfig(), fixture)
	res, err = NewGrok(p).Read([]string{"manual-skill", "tdd"})
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if res.States["manual-skill"] != StateOff || res.States["tdd"] != StateOn {
		t.Errorf("States = %v, want manual-skill off", res.States)
	}
	if !reflect.DeepEqual(res.Disables, []string{"manual-skill"}) {
		t.Errorf("Disables = %v, want [manual-skill]", res.Disables)
	}
	if len(res.ExactDisables) != 0 {
		t.Errorf("ExactDisables = %v, want none for a multiline array", res.ExactDisables)
	}
}

func TestGrokProjectFlagsUntrackedEntryAndNoOpsCreateNothing(t *testing.T) {
	fixture := "[skills]\ndisabled = [\"manual-skill\"]\n"
	rep, got := runGrokProject(t, filepath.Join(t.TempDir(), "home"), fixture,
		[]SkillWrite{{Name: "tdd", State: StateOff}})
	want := "[skills]\ndisabled = [\"manual-skill\", \"tdd\"]\n"
	if got != want {
		t.Errorf("config = %q, want %q", got, want)
	}
	wantFlags := []Flag{{Skill: "manual-skill", Message: "disabled in config but not tracked by fleet's state — left alone"}}
	if !reflect.DeepEqual(rep.Flags, wantFlags) {
		t.Errorf("Flags = %v, want %v", rep.Flags, wantFlags)
	}

	home := filepath.Join(t.TempDir(), "home")
	p := paths.New(home)
	if _, err := NewGrok(p).Project(nil); err != nil {
		t.Fatalf("Project(nil) error = %v", err)
	}
	if _, err := os.Stat(p.GrokConfig()); !os.IsNotExist(err) {
		t.Errorf("config created by a no-op sync: %v", err)
	}
}
