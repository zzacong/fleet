package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zzacong/fleet/internal/paths"
	"github.com/zzacong/fleet/internal/state"
)

// toggleHome builds a home with every harness installed, one stored skill
// ("tdd"), and empty harness configs.
func toggleHome(t *testing.T) *paths.Paths {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	p := paths.New(home)
	writeSkillDir(t, p.SkillsStore(), "tdd", "Red-green-refactor workflow.")
	for _, dir := range []string{p.OpenCodeDir(), p.PiDir(), p.CodexDir(), p.ClaudeDir(), p.CursorDir(), p.BobDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func runToggle(t *testing.T, p *paths.Paths, args ...string) (string, string) {
	t.Helper()
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	root := NewRoot(p)
	root.SetOut(out)
	root.SetErr(errOut)
	root.SetArgs(append([]string{"skill"}, args...))
	t.Cleanup(func() { stdoutTTY = func() bool { return false } })
	if err := root.Execute(); err != nil {
		t.Fatalf("fleet skill %v: error = %v", args, err)
	}
	return out.String(), errOut.String()
}

func runToggleErr(t *testing.T, p *paths.Paths, args ...string) error {
	t.Helper()
	root := NewRoot(p)
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(append([]string{"skill"}, args...))
	return root.Execute()
}

func TestOffRecordsStateAndWritesEachHarnessNativeOff(t *testing.T) {
	p := toggleHome(t)
	// claude can only disable what it can discover: give it a link.
	if err := os.MkdirAll(filepath.Join(p.ClaudeSkills(), "tdd"), 0o755); err != nil {
		t.Fatal(err)
	}

	out, _ := runToggle(t, p, "off", "tdd")

	// State records the pair for every harness fleet can write.
	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatalf("state file: %v", err)
	}
	for _, h := range []string{"opencode", "pi", "codex", "claude"} {
		if !st.IsDisabled("tdd", h) {
			t.Errorf("state: tdd/%s not disabled", h)
		}
	}
	if st.IsDisabled("tdd", "cursor") || st.IsDisabled("tdd", "bob") {
		t.Error("state records cursor/bob, which have no write side")
	}

	// Each config carries its native off marker.
	if body := readFile(t, p.OpenCodeConfig()); !strings.Contains(body, `"action": "skill.use"`) || !strings.Contains(body, `"resource": "tdd"`) {
		t.Errorf("opencode config:\n%s", body)
	}
	if body := readFile(t, p.PiSettings()); !strings.Contains(body, "-skills/tdd/SKILL.md") {
		t.Errorf("pi settings:\n%s", body)
	}
	if body := readFile(t, p.CodexConfig()); !strings.Contains(body, `name = "tdd"`) || !strings.Contains(body, "enabled = false") {
		t.Errorf("codex config:\n%s", body)
	}
	if body := readFile(t, p.ClaudeSettings()); !strings.Contains(body, `"tdd": "off"`) {
		t.Errorf("claude settings:\n%s", body)
	}

	// The report leads with the outcome line, and Cursor/Bob get the
	// no-op message.
	for _, want := range []string{
		`skill: opencode: disabled "tdd"`,
		`skill: pi: disabled "tdd"`,
		`skill: codex: disabled "tdd"`,
		`skill: claude: disabled "tdd"`,
		`skill: cursor: no per-skill disable mechanism — disable "tdd" is a no-op`,
		`skill: bob: no per-skill disable mechanism — disable "tdd" is a no-op`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `sync: opencode: disabled "tdd"`) {
		t.Errorf("per-harness sync lines duplicate the outcome line:\n%s", out)
	}
}

func TestOffWorksForACustomSkill(t *testing.T) {
	// A custom skill lives in a tracked collection, not the canonical
	// store. On every native-scanning link harness its managed link is the
	// lever: disabling removes the link and writes no config off-entry.
	// Claude keeps its config lever (skillOverrides).
	p, collection := adoptHome(t)
	writeSkillDir(t, collection, "my-notes", "Personal notes.")
	if _, _, err := runSync(t, p); err != nil {
		t.Fatalf("sync: %v", err)
	}
	target := filepath.Join(collection, "my-notes")

	out, _ := runToggle(t, p, "off", "my-notes")

	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatalf("state file: %v", err)
	}
	for _, h := range []string{"opencode", "pi", "codex", "claude", "cursor", "bob"} {
		if !st.IsDisabled("my-notes", h) {
			t.Errorf("state: my-notes/%s not disabled", h)
		}
	}

	// The five native-scanning link harnesses lose the managed link.
	for _, dir := range []string{p.OpenCodeSkills(), p.PiSkills(), p.CodexSkills(), p.CursorSkills(), p.BobSkills()} {
		if _, err := os.Lstat(filepath.Join(dir, "my-notes")); !os.IsNotExist(err) {
			t.Errorf("link in %s survived the disable", dir)
		}
	}
	// No config off-entry is written for the custom.
	for _, path := range []string{p.OpenCodeConfig(), p.PiSettings(), p.CodexConfig()} {
		if body := readFile(t, path); strings.Contains(body, "my-notes") {
			t.Errorf("%s wrote a custom off-entry:\n%s", filepath.Base(path), body)
		}
	}
	// Claude is not link-toggled: its link stays and its override lands.
	if body := readFile(t, p.ClaudeSettings()); !strings.Contains(body, `"my-notes": "off"`) {
		t.Errorf("claude settings missing the override:\n%s", body)
	}
	if got, err := os.Readlink(filepath.Join(p.ClaudeSkills(), "my-notes")); err != nil || got != target {
		t.Errorf("claude link = %q, %v; want the managed link present", got, err)
	}
	for _, want := range []string{`skill: opencode: disabled "my-notes"`, `skill: bob: disabled "my-notes"`} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}

	// ls renders absent on the five and off on claude.
	jsonOut := runLs(t, p, "--json")
	for _, want := range []string{
		`"opencode": "absent"`, `"pi": "absent"`, `"codex": "absent"`,
		`"cursor": "absent"`, `"bob": "absent"`, `"claude": "off"`,
	} {
		if !strings.Contains(jsonOut, want) {
			t.Errorf("ls missing %s after disabling the custom:\n%s", want, jsonOut)
		}
	}

	// Enabling recreates the managed link on the five.
	out, _ = runToggle(t, p, "on", "my-notes")
	for _, dir := range []string{p.OpenCodeSkills(), p.PiSkills(), p.CodexSkills(), p.CursorSkills(), p.BobSkills()} {
		if got, err := os.Readlink(filepath.Join(dir, "my-notes")); err != nil || got != target {
			t.Errorf("link in %s after on = %q, %v; want %q", dir, got, err, target)
		}
	}
	if !strings.Contains(out, `skill: opencode: enabled "my-notes"`) {
		t.Errorf("output missing the custom-skill enable outcome:\n%s", out)
	}

	// A name in no home (neither store nor custom) is still rejected.
	if err := runToggleErr(t, p, "off", "no-such-skill"); err == nil {
		t.Error("off with an unknown skill should still fail")
	}
}

func TestOffWithHarnessFlagTouchesOnlyThatHarness(t *testing.T) {
	p := toggleHome(t)

	out, _ := runToggle(t, p, "off", "tdd", "--harness", "pi")

	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsDisabled("tdd", "pi") {
		t.Error("state: tdd/pi not disabled")
	}
	if st.IsDisabled("tdd", "opencode") {
		t.Error("state: tdd/opencode disabled, want untouched")
	}
	if body := readFile(t, p.OpenCodeConfig()); body != "" {
		t.Errorf("opencode config written without a target: %q", body)
	}
	if body := readFile(t, p.PiSettings()); !strings.Contains(body, "-skills/tdd/SKILL.md") {
		t.Errorf("pi settings:\n%s", body)
	}
	if !strings.Contains(out, `skill: pi: disabled "tdd"`) {
		t.Errorf("output missing the pi outcome:\n%s", out)
	}
	if strings.Contains(out, "skill: opencode: disabled") {
		t.Errorf("output reports untargeted harnesses:\n%s", out)
	}
}

func TestOnRemovesStateAndStripsFleetMarkers(t *testing.T) {
	p := toggleHome(t)
	runToggle(t, p, "off", "tdd")

	out, _ := runToggle(t, p, "on", "tdd")

	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"opencode", "pi", "codex", "claude"} {
		if st.IsDisabled("tdd", h) {
			t.Errorf("state: tdd/%s still disabled", h)
		}
	}

	for _, path := range []string{p.OpenCodeConfig(), p.PiSettings(), p.CodexConfig(), p.ClaudeSettings()} {
		body := readFile(t, path)
		if strings.Contains(body, "tdd") {
			t.Errorf("%s still mentions tdd after enabling:\n%s", filepath.Base(path), body)
		}
	}
	for _, want := range []string{
		`skill: opencode: enabled "tdd"`,
		`skill: pi: enabled "tdd"`,
		`skill: codex: enabled "tdd"`,
		`skill: claude: enabled "tdd"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestOffRejectsUnknownSkillsAndHarnesses(t *testing.T) {
	p := toggleHome(t)

	if err := runToggleErr(t, p, "off", "no-such-skill"); err == nil {
		t.Error("off with an unknown skill should fail")
	}
	if err := runToggleErr(t, p, "off", "tdd", "--harness", "bogus"); err == nil {
		t.Error("off with an unknown harness should fail")
	}
	if _, err := os.Stat(p.FleetStateFile()); !os.IsNotExist(err) {
		t.Error("a rejected toggle must not create the state file")
	}
}

func TestOffWithUninstalledHarnessFails(t *testing.T) {
	p := paths.New(filepath.Join(t.TempDir(), "home"))
	writeSkillDir(t, p.SkillsStore(), "tdd", "desc")
	if err := os.MkdirAll(p.OpenCodeDir(), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := runToggleErr(t, p, "off", "tdd", "--harness", "pi"); err == nil {
		t.Error("off --harness pi without pi installed should fail")
	}
}

func TestOffOnUninstalledHarnessByNameListsIt(t *testing.T) {
	p := toggleHome(t)
	if err := runToggleErr(t, p, "off", "tdd", "--harness", "cursor", "--harness", "bogus"); err == nil {
		t.Error("want error for unknown harness")
	}
}

func TestOnForSkillNeverToggledIsQuietlyFine(t *testing.T) {
	p := toggleHome(t)
	out, _ := runToggle(t, p, "on", "tdd")

	// No state entry existed, nothing to strip: the command succeeds and
	// says so without claiming a change that did not happen.
	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"opencode", "pi", "codex", "claude"} {
		if st.IsDisabled("tdd", h) {
			t.Errorf("state: tdd/%s disabled after on", h)
		}
	}
	for _, want := range []string{
		`skill: opencode: "tdd" is already enabled`,
		`skill: pi: "tdd" is already enabled`,
		`skill: codex: "tdd" is already enabled`,
		`skill: claude: "tdd" is already enabled`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `skill: opencode: enabled "tdd"`) {
		t.Errorf("output claims a change that did not happen:\n%s", out)
	}
}

func TestAmbientFlagsAboutOtherSkillsStayOutOfToggleOutput(t *testing.T) {
	// pi's config disables a skill fleet doesn't track. That finding
	// belongs to sync and doctor; the toggle's report is about the
	// toggled skill, so the flag stays out of it.
	p := toggleHome(t)
	if err := os.MkdirAll(filepath.Dir(p.PiSettings()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.PiSettings(), []byte(`{"skills": ["-skills/manual-skill/SKILL.md"]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	out, _ := runToggle(t, p, "off", "tdd")

	for _, want := range []string{
		`skill: opencode: disabled "tdd"`,
		`skill: pi: disabled "tdd"`,
		`skill: codex: disabled "tdd"`,
		`skill: claude: disabled "tdd"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "manual-skill") || strings.Contains(out, "left alone") {
		t.Errorf("ambient flags leaked into the toggle report:\n%s", out)
	}

	// The explicit sync verb is where the finding belongs.
	syncOut, _ := runToggle(t, p, "sync")
	if !strings.Contains(syncOut, "sync: pi/manual-skill: disabled in config but not tracked by fleet's state") {
		t.Errorf("sync missing the pi manual-edit flag:\n%s", syncOut)
	}
}

func TestFlagThatBlocksTheTogglePrintsOnceAndDropsTheHarness(t *testing.T) {
	// pi's config excludes tdd with a !glob fleet doesn't own: enabling
	// removes fleet's exact entry but the skill stays off. The outcome
	// line must not claim pi, and the flag prints once even though both
	// the direct write and the sync pass flag it.
	p := toggleHome(t)
	if err := os.MkdirAll(filepath.Dir(p.PiSettings()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.PiSettings(), []byte(`{"skills": ["-skills/tdd/SKILL.md", "!t*"]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	out, _ := runToggle(t, p, "on", "tdd", "--harness", "pi")

	if strings.Contains(out, `enabled "tdd"`) {
		t.Errorf("outcome claims pi, where a glob still excludes the skill:\n%s", out)
	}
	if got := strings.Count(out, "pi/tdd:"); got != 1 {
		t.Errorf("want exactly one flag line about pi/tdd, got %d:\n%s", got, out)
	}
	if !strings.Contains(out, "still excluded by a !glob entry") {
		t.Errorf("output missing the glob flag:\n%s", out)
	}
}

func TestDisablingNeverTouchesTheCanonicalStore(t *testing.T) {
	// The skill's files must survive off/on byte for byte: the skills CLI
	// keeps updating disabled skills, so the store stays pristine.
	p := toggleHome(t)
	hash := func() string {
		body, err := os.ReadFile(filepath.Join(p.SkillsStore(), "tdd", "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	before := hash()

	runToggle(t, p, "off", "tdd")
	runToggle(t, p, "on", "tdd")

	if after := hash(); after != before {
		t.Errorf("canonical store changed:\n%q\nwas\n%q", after, before)
	}
	entries, err := os.ReadDir(p.SkillsStore())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "tdd" {
		t.Errorf("store contents = %v, want just tdd", entries)
	}
}

func TestSyncRunsOnLsAndReportsToStderr(t *testing.T) {
	p := fakeHome(t) // has manual disables: opencode git-*, pi tdd, codex deploy-vercel

	// The state file disables tdd for opencode; sync must add the V2 deny
	// before the table is built.
	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatal(err)
	}
	st.SetDisabled("tdd", "opencode")
	if err := state.Save(p.FleetStateFile(), st); err != nil {
		t.Fatal(err)
	}

	out, errOut := runLsFull(t, p)

	if body := readFile(t, p.OpenCodeConfig()); !strings.Contains(body, `"resource": "tdd"`) {
		t.Errorf("sync did not project the opencode disable:\n%s", body)
	}
	// Machine-readable stdout stays clean; findings go to stderr. The pi
	// exclusion and codex block are manual edits fleet doesn't track.
	if strings.Contains(out, "sync:") {
		t.Errorf("sync findings leaked to stdout:\n%s", out)
	}
	if !strings.Contains(errOut, "sync: pi/tdd: disabled in config but not tracked by fleet's state") {
		t.Errorf("stderr missing the pi manual-edit flag:\n%s", errOut)
	}
	if !strings.Contains(errOut, "sync: codex/deploy-vercel: disabled in config but not tracked by fleet's state") {
		t.Errorf("stderr missing the codex manual-edit flag:\n%s", errOut)
	}
}

func runLsFull(t *testing.T, p *paths.Paths) (string, string) {
	t.Helper()
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	root := NewRoot(p)
	root.SetOut(out)
	root.SetErr(errOut)
	root.SetArgs([]string{"skill", "ls"})
	t.Cleanup(func() { stdoutTTY = func() bool { return false } })
	if err := root.Execute(); err != nil {
		t.Fatalf("fleet skill ls: error = %v", err)
	}
	return out.String(), errOut.String()
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(body)
}

func TestAmbientSyncReportsRedundantLinkRemovals(t *testing.T) {
	// The skills CLI recreated its link spam; the next fleet command's
	// sync cleans it and says so on the command's report channel.
	p := toggleHome(t)
	if err := os.MkdirAll(p.OpenCodeSkills(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(p.SkillsStore(), "tdd"), filepath.Join(p.OpenCodeSkills(), "tdd")); err != nil {
		t.Fatal(err)
	}

	out, _ := runToggle(t, p, "on", "tdd")

	if !strings.Contains(out, `sync: opencode: removed redundant link "tdd" — opencode scans the canonical store natively`) {
		t.Errorf("output missing the removal report:\n%s", out)
	}
	// Idempotent: the next command reports nothing.
	out, _ = runToggle(t, p, "off", "tdd")
	if strings.Contains(out, "removed redundant link") {
		t.Errorf("second run removed links again:\n%s", out)
	}
}

func TestOffCustomWithHarnessFlagRemovesOnlyThatLink(t *testing.T) {
	// --harness narrows a custom toggle to one native-scanning harness's
	// managed link: that link goes, the others stay, and no config
	// off-entry is written.
	p, collection := adoptHome(t)
	writeSkillDir(t, collection, "my-notes", "Personal notes.")
	if _, _, err := runSync(t, p); err != nil {
		t.Fatal(err)
	}
	linkDirs := map[string]string{
		"opencode": p.OpenCodeSkills(),
		"pi":       p.PiSkills(),
		"codex":    p.CodexSkills(),
		"cursor":   p.CursorSkills(),
		"bob":      p.BobSkills(),
	}
	for _, h := range []string{"opencode", "pi", "codex", "cursor", "bob"} {
		if err := runToggleErr(t, p, "off", "my-notes", "--harness", h); err != nil {
			t.Fatalf("off --harness %s: %v", h, err)
		}
		if _, err := os.Lstat(filepath.Join(linkDirs[h], "my-notes")); !os.IsNotExist(err) {
			t.Errorf("%s link survived its own --harness off", h)
		}
	}
	// Untargeted claude keeps its link and is never config-disabled.
	if _, err := os.Lstat(filepath.Join(p.ClaudeSkills(), "my-notes")); err != nil {
		t.Errorf("claude link removed though claude was not targeted: %v", err)
	}
	for _, path := range []string{p.OpenCodeConfig(), p.PiSettings(), p.CodexConfig()} {
		if body := readFile(t, path); strings.Contains(body, "my-notes") {
			t.Errorf("%s wrote a custom off-entry:\n%s", filepath.Base(path), body)
		}
	}
}

func TestLsTableShowsAbsentForACustomWithNoLink(t *testing.T) {
	// A custom skill with no managed link reads as a bare dash in the
	// table for every harness whose lever is the link; claude, which is
	// config-toggled, reads off once its override is written.
	p, collection := adoptHome(t)
	writeSkillDir(t, collection, "scratch", "Scratch notes.")
	if _, _, err := runSync(t, p); err != nil {
		t.Fatal(err)
	}
	if err := runToggleErr(t, p, "off", "scratch"); err != nil {
		t.Fatal(err)
	}

	row := tableRow(t, runLs(t, p), "scratch")
	if got := strings.Count(row, "-"); got < 5 {
		t.Errorf("unlinked custom row has %d dash cells, want one per native scanner: %q", got, row)
	}
	if !strings.Contains(row, "off") {
		t.Errorf("claude cell should read off: %q", row)
	}
}

func TestOffAndOnToggleACustomSkillThroughBobsLink(t *testing.T) {
	// Bob has no config lever; for a custom skill his one lever is the
	// managed link. Disabling removes it, enabling restores it, and sync
	// never recreates a hidden one.
	p, collection := adoptHome(t)
	writeSkillDir(t, collection, "my-notes", "Personal notes.")
	target := filepath.Join(collection, "my-notes")
	if _, _, err := runSync(t, p); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(p.BobSkills(), "my-notes")

	out, _ := runToggle(t, p, "off", "my-notes")
	if !strings.Contains(out, `skill: bob: disabled "my-notes"`) {
		t.Errorf("output missing the bob outcome:\n%s", out)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Error("bob link survived the disable")
	}

	// sync must not recreate the hidden link.
	if out, _, err := runSync(t, p); err != nil {
		t.Fatal(err)
	} else if strings.TrimSpace(out) != "" {
		t.Errorf("sync reported work after a hidden disable:\n%s", out)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Error("bob link came back after sync")
	}

	out, _ = runToggle(t, p, "on", "my-notes")
	if !strings.Contains(out, `skill: bob: enabled "my-notes"`) {
		t.Errorf("output missing the bob outcome:\n%s", out)
	}
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Errorf("bob link after on = %q (err %v), want %q", got, err, target)
	}
}

func TestToggleRefusesHiddenHarnessWithUnhideHint(t *testing.T) {
	p := harnessHome(t)
	writeSkillDir(t, p.FleetHomeSkills(), "notes", "Notes.")
	if _, err := runHarnessCmd(t, p, "hide", "bob"); err != nil {
		t.Fatalf("hide bob: %v", err)
	}

	err := runToggleErr(t, p, "off", "notes", "--harness", "bob")
	if err == nil || !strings.Contains(err.Error(), "fleet harness unhide bob") {
		t.Errorf("toggle --harness bob error = %v, want the unhide hint", err)
	}
}
