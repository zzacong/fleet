package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zzacong/fleet/internal/customs"
	"github.com/zzacong/fleet/internal/harness"
	"github.com/zzacong/fleet/internal/outdated"
	"github.com/zzacong/fleet/internal/paths"
	"github.com/zzacong/fleet/internal/snapshot"
	"github.com/zzacong/fleet/internal/state"
	fleetsync "github.com/zzacong/fleet/internal/sync"
)

// tuiHome builds a home with every harness installed, two installed skills
// ("tdd", "git-helper") with lockfile provenance, and a tracked custom
// ("my-notes") — the grouping the matrix renders.
func tuiHome(t *testing.T) *paths.Paths {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	p := paths.New(home)
	tracked := filepath.Join(t.TempDir(), "tracked")
	collection := filepath.Join(tracked, "skills")
	writeSkillDir(t, p.SkillsStore(), "tdd", "Red-green-refactor workflow for tests.")
	writeSkillDir(t, p.SkillsStore(), "git-helper", "Wraps common git workflows.")
	writeSkillDir(t, collection, "my-notes", "Personal note-taking conventions.")
	for _, dir := range []string{p.OpenCodeDir(), p.PiDir(), p.CodexDir(), p.ClaudeDir(), p.CursorDir(), p.BobDir(), p.AntigravityAppDir(), p.GrokDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, p.FleetConfigFile(), `{"skillsDirs": ["`+collection+`"]}`)
	writeLock(t, p)
	return p
}

// writeFile writes body to path, creating the parent dir.
func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeSkillDir(t *testing.T, store, dir, description string) {
	t.Helper()
	path := filepath.Join(store, dir, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + dir + "\ndescription: " + description + "\n---\n\n# " + dir + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeLock(t *testing.T, p *paths.Paths) {
	t.Helper()
	lock := `{"version": 3, "skills": {
		"tdd": {
			"source": "mattpocock/skills",
			"sourceType": "github",
			"skillPath": "skills/tdd/SKILL.md",
			"skillFolderHash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		},
		"git-helper": {
			"source": "mattpocock/skills",
			"sourceType": "github",
			"skillPath": "skills/git-helper/SKILL.md",
			"skillFolderHash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		}
	}}`
	if err := os.WriteFile(p.SkillLock(), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
}

// opencodeDenies reports whether an opencode config disables a skill in
// either dialect: the V1 key map or a V2 {action, resource, effect} rule.
func opencodeDenies(body, name string) bool {
	if strings.Contains(body, `"`+name+`": "deny"`) {
		return true
	}
	return strings.Contains(body, `"resource": "`+name+`"`) && strings.Contains(body, `"effect": "deny"`)
}

// noNetwork is the stubbed GitHub seam: any fetch is a test failure. The
// matrix must work from the lockfile and the configs alone.
type noNetwork struct{}

func (noNetwork) FetchTree(context.Context, string, string, string, string) (outdated.TreeResponse, error) {
	return outdated.TreeResponse{}, errors.New("tests must not reach the network")
}

// Fresh has nothing cached, so every repo is pending.
func (noNetwork) Fresh(string, string, string) (outdated.TreeResponse, bool) {
	return outdated.TreeResponse{}, false
}

func (noNetwork) Revalidate(context.Context, string, string, string) (outdated.TreeResponse, error) {
	return outdated.TreeResponse{}, errors.New("tests must not reach the network")
}

func stubTreeClient(t *testing.T) {
	t.Helper()
	prev := newTreeClient
	newTreeClient = func(*paths.Paths) outdated.CachedTreeClient { return noNetwork{} }
	t.Cleanup(func() { newTreeClient = prev })
}

// newTestModel builds the model the way Run's prepare step does, minus the
// program itself.
func newTestModel(t *testing.T, p *paths.Paths) model {
	t.Helper()
	stubTreeClient(t)
	loaded, err := loadSnapshot(p, false)
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	return newModel(p, loaded.Report, false)
}

// The keys the tests drive the model with.

var (
	keySpace = tea.KeyPressMsg{Code: tea.KeySpace}
	keyEnter = tea.KeyPressMsg{Code: tea.KeyEnter}
	keyEsc   = tea.KeyPressMsg{Code: tea.KeyEsc}
	keyDown  = tea.KeyPressMsg{Code: tea.KeyDown}
	keyRight = tea.KeyPressMsg{Code: tea.KeyRight}
	keySlash = tea.KeyPressMsg{Code: '/'}
	keyR     = tea.KeyPressMsg{Code: 'r'}
	keyU     = tea.KeyPressMsg{Code: 'u'}
	keyA     = tea.KeyPressMsg{Code: 'A', Text: "A"}
	keyY     = tea.KeyPressMsg{Code: 'y', Text: "y"}
	keyN     = tea.KeyPressMsg{Code: 'n', Text: "n"}
	keyHelp  = tea.KeyPressMsg{Code: '?', Text: "?"}
)

func sendKey(m model, k tea.KeyPressMsg) model {
	m2, _ := m.Update(k)
	return m2.(model)
}

func typeText(m model, s string) model {
	for _, r := range s {
		m = sendKey(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return m
}

// selectSkill narrows the list to one skill and closes the filter again:
// the selection lands on it, ready for staging. (Space types into the
// filter while it holds focus, so it must be closed first.)
func selectSkill(m model, query string) model {
	m = sendKey(m, keySlash)
	m = typeText(m, query)
	return sendKey(m, keyEsc)
}

// moveRight shifts the column cursor times columns to the right.
func moveRight(m model, times int) model {
	for i := 0; i < times; i++ {
		m = sendKey(m, keyRight)
	}
	return m
}

// settle runs a command and feeds its message back into the model — the
// same loop tea.Run would drive, without a terminal. A reload hands back
// its background update checks as a follow-up; these tests stub the network
// and do not drive them, so the follow-up is dropped here. Tests that need a
// check result send checkMsg directly.
func settle(t *testing.T, m model, cmd tea.Cmd) model {
	t.Helper()
	if cmd == nil {
		t.Fatal("no command to settle")
	}
	m2, _ := m.Update(cmd())
	return m2.(model)
}

// pressRefresh presses r and settles the reload it schedules.
func pressRefresh(t *testing.T, m model) model {
	t.Helper()
	m2, cmd := m.Update(keyR)
	return settle(t, m2.(model), cmd)
}

func findRow(t *testing.T, m model, name string) *snapshot.SkillRow {
	t.Helper()
	for i := range m.rows {
		if m.rows[i].Name == name {
			return &m.rows[i]
		}
	}
	t.Fatalf("row %q not found", name)
	return nil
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

func requireMissing(t *testing.T, path, what string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s exists after the operation (%s)", what, path)
	}
}

func requireExists(t *testing.T, path, what string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("%s missing (%s): %v", what, path, err)
	}
}

// seedDisable records a disable in the state file, the way the on/off
// verbs do, without projecting it.
func seedDisable(t *testing.T, p *paths.Paths, skill, harnessName string) {
	t.Helper()
	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatal(err)
	}
	st.SetDisabled(skill, harnessName)
	if err := state.Save(p.FleetStateFile(), st); err != nil {
		t.Fatal(err)
	}
}

// seedLink creates a skills-CLI-style per-agent link into the canonical
// store — the redundant kind sync exists to remove.
func seedLink(t *testing.T, p *paths.Paths, skillsDir, name string) {
	t.Helper()
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(p.SkillsStore(), name), filepath.Join(skillsDir, name)); err != nil {
		t.Fatal(err)
	}
}

// Column indices in harness.All's order.
const (
	colOpenCode = 0
	colPi       = 1
	colCodex    = 2
	colClaude   = 3
	colCursor   = 4
	colBob      = 5
)

func TestStageThenApplyWritesStateAndHarnessConfigs(t *testing.T) {
	p := tuiHome(t)
	m := newTestModel(t, p)

	// Focus the tdd row: the tracked custom and git-helper don't match.
	m = selectSkill(m, "tdd")
	if got := m.selectedName(); got != "tdd" {
		t.Fatalf("selected %q, want tdd", got)
	}

	// Stage opencode (col 0), move two right, stage codex (col 2).
	m = sendKey(m, keySpace)
	m = moveRight(m, 2)
	m = sendKey(m, keySpace)
	if len(m.staged) != 2 {
		t.Fatalf("staged %d cells, want 2", len(m.staged))
	}

	// Nothing is written until enter.
	requireMissing(t, p.FleetStateFile(), "state file")

	m2, cmd := m.Update(keyEnter)
	m = m2.(model)

	// The state file records exactly the staged cells: the sparse schema
	// lists only disables, and only for harnesses with a write side.
	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsDisabled("tdd", "opencode") || !st.IsDisabled("tdd", "codex") {
		t.Errorf("state does not record the staged disables: %v", st.Names())
	}
	for _, h := range []string{"pi", "claude", "cursor", "bob"} {
		if st.IsDisabled("tdd", h) {
			t.Errorf("state disables tdd for %s without a staged change", h)
		}
	}

	// Each harness got its own native off marker; the others were untouched.
	// Opencode resolves the deny to whichever rule shape its config uses.
	if body := readFile(t, p.OpenCodeConfig()); !opencodeDenies(body, "tdd") {
		t.Errorf("opencode config:\n%s", body)
	}
	if body := readFile(t, p.CodexConfig()); !strings.Contains(body, `name = "tdd"`) || !strings.Contains(body, "enabled = false") {
		t.Errorf("codex config:\n%s", body)
	}
	if body := readFile(t, p.PiSettings()); strings.Contains(body, "tdd") {
		t.Errorf("pi touched without a staged change:\n%s", body)
	}
	requireMissing(t, p.ClaudeSettings(), "claude settings")

	// The confirmation names the count and the next-session note.
	if !strings.Contains(m.notice.text, "applied 2 changes") || !strings.Contains(m.notice.text, "next session") {
		t.Errorf("apply notice: %q", m.notice.text)
	}

	// The reload that follows lands the new states in the rows.
	m = settle(t, m, cmd)
	row := findRow(t, m, "tdd")
	if row.States["opencode"] != string(harness.StateOff) || row.States["codex"] != string(harness.StateOff) {
		t.Errorf("rows after apply: opencode=%s codex=%s, want off/off", row.States["opencode"], row.States["codex"])
	}
	if row.States["pi"] != string(harness.StateOn) {
		t.Errorf("rows after apply: pi=%s, want on", row.States["pi"])
	}
}

func TestApplyEnableStripsMarkersBeforeSync(t *testing.T) {
	p := tuiHome(t)
	// Seed: tdd disabled for pi, projected by the adapter itself.
	seedDisable(t, p, "tdd", "pi")
	if _, err := harness.NewPi(p).Project([]harness.SkillWrite{{Name: "tdd", State: harness.StateOff}}); err != nil {
		t.Fatal(err)
	}

	m := newTestModel(t, p)
	m = selectSkill(m, "tdd")
	m = moveRight(m, colPi)
	m = sendKey(m, keySpace) // the cell is off; staging targets on

	m2, cmd := m.Update(keyEnter)
	m = m2.(model)

	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatal(err)
	}
	if st.IsDisabled("tdd", "pi") {
		t.Error("state still disables tdd/pi after the enable")
	}
	if body := readFile(t, p.PiSettings()); strings.Contains(body, "-skills/tdd/SKILL.md") {
		t.Errorf("pi exclusion survived the enable (sync would flag it):\n%s", body)
	}

	m = settle(t, m, cmd)
	row := findRow(t, m, "tdd")
	if row.States["pi"] != string(harness.StateOn) {
		t.Errorf("pi=%s after enable, want on", row.States["pi"])
	}
}

func TestEscDiscardsStagedWithoutWriting(t *testing.T) {
	p := tuiHome(t)
	m := newTestModel(t, p)

	m = selectSkill(m, "tdd")
	m = sendKey(m, keySpace)
	if len(m.staged) != 1 {
		t.Fatalf("staged %d cells, want 1", len(m.staged))
	}
	m = sendKey(m, keyEsc)
	if len(m.staged) != 0 {
		t.Fatalf("staged %d cells after esc, want 0", len(m.staged))
	}

	requireMissing(t, p.FleetStateFile(), "state file")
	requireMissing(t, p.OpenCodeConfig(), "opencode config")
}

func TestTogglesForStoredSkillsOnCursorAndBobAreExplainedNoOps(t *testing.T) {
	// A stored skill is visible to Bob/Cursor natively, and neither has a
	// config lever, so there is nothing to toggle. (A custom skill does
	// have a lever there: its managed link.)
	p := tuiHome(t)
	for _, tc := range []struct {
		name   string
		column int
	}{
		{"cursor", colCursor},
		{"bob", colBob},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t, p)
			m = selectSkill(m, "tdd")
			m = moveRight(m, tc.column)
			m = sendKey(m, keySpace)

			if len(m.staged) != 0 {
				t.Fatalf("staged a cell in %s, which has no write side", tc.name)
			}
			if !strings.Contains(m.notice.text, "no per-skill disable mechanism") || !strings.Contains(m.notice.text, tc.name) {
				t.Errorf("notice: %q", m.notice.text)
			}

			// Enter with nothing staged writes nothing.
			m2, cmd := m.Update(keyEnter)
			m = m2.(model)
			if cmd != nil {
				t.Error("enter after a blocked stage returned a command")
			}
			if !strings.Contains(m.notice.text, "nothing staged") {
				t.Errorf("notice: %q", m.notice.text)
			}
			requireMissing(t, p.FleetStateFile(), "state file")
		})
	}
}

func TestToggleOnUndiscoverableClaudeCellSaysSo(t *testing.T) {
	p := tuiHome(t)
	m := newTestModel(t, p)

	m = selectSkill(m, "tdd")
	m = moveRight(m, colClaude)
	m = sendKey(m, keySpace)
	if len(m.staged) != 0 {
		t.Fatal("staged a cell claude cannot discover")
	}
	if !strings.Contains(m.notice.text, `isn't discoverable by claude`) {
		t.Errorf("notice: %q", m.notice.text)
	}

	// A link is claude's only discovery path. Once it exists, the same
	// cell toggles — and refresh (through the core) is what makes the
	// matrix see it.
	seedLink(t, p, p.ClaudeSkills(), "tdd")
	m = pressRefresh(t, m)
	m = sendKey(m, keySpace)
	if len(m.staged) != 1 {
		t.Fatalf("staged %d cells after the link appeared, want 1", len(m.staged))
	}

	m2, cmd := m.Update(keyEnter)
	m = m2.(model)
	if body := readFile(t, p.ClaudeSettings()); !strings.Contains(body, `"tdd": "off"`) {
		t.Errorf("claude settings:\n%s", body)
	}
	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsDisabled("tdd", "claude") {
		t.Error("state does not record tdd/claude")
	}
	m = settle(t, m, cmd)
	row := findRow(t, m, "tdd")
	if row.States["claude"] != string(harness.StateOff) {
		t.Errorf("claude=%s after apply, want off", row.States["claude"])
	}
}

func TestFilterNarrowsRowsAndSelectionFollows(t *testing.T) {
	p := tuiHome(t)
	m := newTestModel(t, p)

	// Rows render custom-first, then by source repo: my-notes, then
	// git-helper and tdd from mattpocock/skills.
	if got := m.selectedName(); got != "my-notes" {
		t.Fatalf("first row %q, want my-notes (custom first)", got)
	}
	m = sendKey(m, keyDown)
	if got := m.selectedName(); got != "git-helper" {
		t.Fatalf("second row %q, want git-helper", got)
	}

	// Filtering to git-helper and tdd keeps the selection on its skill
	// (followed by name, not clamped by index — clamping would land on
	// tdd, one row down).
	m = sendKey(m, keySlash)
	m = typeText(m, "workflow")
	if got := m.selectedName(); got != "git-helper" {
		t.Fatalf("selection after filter %q, want git-helper", got)
	}

	// Esc clears the filter and the selection stays put.
	m = sendKey(m, keyEsc)
	if len(m.filtered()) != 3 {
		t.Fatalf("%d rows after esc, want 3", len(m.filtered()))
	}
	if got := m.selectedName(); got != "git-helper" {
		t.Fatalf("selection after esc %q, want git-helper", got)
	}

	// Filtering away the selection clamps to the nearest row.
	m = sendKey(m, keySlash)
	m = typeText(m, "git")
	if got := m.selectedName(); got != "git-helper" || len(m.filtered()) != 1 {
		t.Fatalf("filtered selection %q (%d rows), want git-helper (1)", got, len(m.filtered()))
	}
}

func TestRefreshRebuildsRowsThroughTheCore(t *testing.T) {
	p := tuiHome(t)
	m := newTestModel(t, p)

	// Out of band: the state file and the config change behind the
	// matrix's back, exactly as a CLI verb in another terminal would.
	seedDisable(t, p, "git-helper", "codex")
	if _, err := harness.NewCodex(p).Project([]harness.SkillWrite{{Name: "git-helper", State: harness.StateOff}}); err != nil {
		t.Fatal(err)
	}

	m = pressRefresh(t, m)
	row := findRow(t, m, "git-helper")
	if row.States["codex"] != string(harness.StateOff) {
		t.Errorf("codex=%s after refresh, want off", row.States["codex"])
	}
}

func TestApplyRunsSyncAndRemovesRedundantLinks(t *testing.T) {
	p := tuiHome(t)
	seedLink(t, p, p.OpenCodeSkills(), "tdd")

	m := newTestModel(t, p)
	m = selectSkill(m, "tdd")
	m = sendKey(m, keySpace)
	m2, cmd := m.Update(keyEnter)
	m = m2.(model)

	// The apply went through sync, not just the state file.
	requireMissing(t, filepath.Join(p.OpenCodeSkills(), "tdd"), "redundant link")
	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsDisabled("tdd", "opencode") {
		t.Error("state does not record tdd/opencode")
	}
	m = settle(t, m, cmd)
	row := findRow(t, m, "tdd")
	if row.States["opencode"] != string(harness.StateOff) {
		t.Errorf("opencode=%s after apply, want off", row.States["opencode"])
	}
}

func TestPrepareSyncsBeforeTheFirstFrame(t *testing.T) {
	p := tuiHome(t)
	seedDisable(t, p, "tdd", "opencode")
	seedLink(t, p, p.OpenCodeSkills(), "tdd")

	stubTreeClient(t)
	m, err := prepare(p, false)
	if err != nil {
		t.Fatal(err)
	}

	// Sync converged the config with the state file and cleaned the link
	// before the matrix rendered anything. Opencode resolves the deny to
	// whichever rule shape its config uses.
	if body := readFile(t, p.OpenCodeConfig()); !opencodeDenies(body, "tdd") {
		t.Errorf("opencode config after launch sync:\n%s", body)
	}
	requireMissing(t, filepath.Join(p.OpenCodeSkills(), "tdd"), "redundant link")
	if !strings.Contains(m.notice.text, "sync:") {
		t.Errorf("launch notice: %q", m.notice.text)
	}
	row := findRow(t, m, "tdd")
	if row.States["opencode"] != string(harness.StateOff) {
		t.Errorf("opencode=%s in the first frame, want off", row.States["opencode"])
	}
}

func TestSyncNoticeCountsCustomLinks(t *testing.T) {
	// The launch notice must report the custom-visibility work sync does,
	// not just removals and enablement flips.
	reports := []fleetsync.Report{
		{
			Harness: "bob",
			Linked:  []harness.LinkResult{{Harness: harness.Bob, Name: "my-notes", Target: "/repo/skills/my-notes"}},
		},
	}
	got := syncNotice(reports)
	if !strings.Contains(got, "1 custom link added") {
		t.Errorf("syncNotice = %q, want the link count", got)
	}
	if strings.Contains(got, "wired") {
		t.Errorf("syncNotice = %q, should carry no wiring vocabulary", got)
	}
}

func TestSyncNoticeCountsLegacyCleanup(t *testing.T) {
	// The one-time migration's removals are user-visible in the launch
	// notice too, so a silent TUI launch still reports what fleet changed.
	reports := []fleetsync.Report{
		{
			Harness: "opencode",
			Cleaned: []harness.LegacyRemoval{
				{Harness: harness.OpenCode, Kind: "collection path", Entry: "/repo/skills"},
			},
		},
	}
	got := syncNotice(reports)
	if !strings.Contains(got, "1 legacy entry removed") {
		t.Errorf("syncNotice = %q, want the legacy count", got)
	}
}

func TestViewCarriesBannerStatusAndHelp(t *testing.T) {
	p := tuiHome(t)
	stubTreeClient(t)
	loaded, err := loadSnapshot(p, false)
	if err != nil {
		t.Fatal(err)
	}
	loud := newModel(p, loaded.Report, false)
	quiet := newModel(p, loaded.Report, true)

	// The hero banner belongs to the TUI launch; --quiet suppresses it.
	if v := loud.View().Content; !strings.Contains(v, "███████╗") {
		t.Error("view without the hero banner")
	}
	if v := quiet.View().Content; strings.Contains(v, "███████╗") {
		t.Error("--quiet view still shows the hero banner")
	}

	// The banner spells FLEET: five glyphs, and after L's bottom bar both
	// E glyphs carry a full-width bottom bar on the fifth line and a full
	// width ╚══════╝ on the sixth — not F's bare ██║/╚═╝ legs. Regressed
	// once into "FLFET"; pin the spelling.
	art := strings.Split(strings.TrimRight(strings.TrimPrefix(bannerArt, "\n"), "\n"), "\n")
	if len(art) != 6 {
		t.Fatalf("banner has %d lines, want 6", len(art))
	}
	const eBottom, eFoot = "███████╗", "╚══════╝"
	if strings.Count(art[4], eBottom) != 3 || strings.Count(art[5], eFoot) != 3 {
		t.Errorf("banner does not spell FLEET — line 5 = %q, line 6 = %q", art[4], art[5])
	}

	// The status bar counts total, installed, custom, outdated — and the
	// staged count appears once something is staged.
	if v := quiet.View().Content; !strings.Contains(v, "3 skills · 2 installed · 1 custom · 0 outdated") {
		t.Errorf("status bar missing counts:\n%s", v)
	}
	quiet = selectSkill(quiet, "tdd")
	quiet = sendKey(quiet, keySpace)
	if v := quiet.View().Content; !strings.Contains(v, "1 staged") {
		t.Error("status bar missing the staged count")
	}

	// The help overlay carries the column abbreviation key and the
	// limitation notes.
	help := quiet.helpOverlay()
	if !strings.Contains(help, "oc = OpenCode") || !strings.Contains(help, "cx = Codex") || !strings.Contains(help, "gb = Grok Build (Cursor)") {
		t.Error("help missing the column abbreviation legend")
	}
	if !strings.Contains(help, "no config off switch") {
		t.Error("help missing the cursor/bob note")
	}
	if !strings.Contains(help, "opencode has no live reload") {
		t.Error("help missing the next-session note")
	}
}

func TestCursorRowRendersOnAFullPageWithGroupHeaders(t *testing.T) {
	p := tuiHome(t)
	// Three skills across two more source repos plus unlocked customs:
	// four groups, so four header lines compete for the body budget.
	for i := 0; i < 10; i++ {
		writeSkillDir(t, p.SkillsStore(), fmt.Sprintf("skill-%02d", i), "Filler skill for scrolling.")
	}
	for i := 10; i < 20; i++ {
		writeSkillDir(t, p.SkillsStore(), fmt.Sprintf("skill-%02d", i), "Filler skill for scrolling.")
	}
	lock := `{"version": 3, "skills": {`
	for i := 0; i < 10; i++ {
		lock += fmt.Sprintf(`"skill-%02d": {"source": "vercel-labs/skills", "sourceType": "github", "skillPath": "skills/skill-%02d/SKILL.md", "skillFolderHash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},`, i, i)
	}
	for i := 10; i < 20; i++ {
		lock += fmt.Sprintf(`"skill-%02d": {"source": "vercel-labs/skills-2", "sourceType": "github", "skillPath": "skills/skill-%02d/SKILL.md", "skillFolderHash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},`, i, i)
	}
	lock += `"tdd": {"source": "mattpocock/skills", "sourceType": "github", "skillPath": "skills/tdd/SKILL.md", "skillFolderHash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}}`
	if err := os.WriteFile(p.SkillLock(), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}

	m := newTestModel(t, p)
	m2, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
	m = m2.(model)

	// Walk to the bottom of the list and make sure the cursor row really
	// renders — the row math alone would leave it pushed out by headers.
	for i := 0; i < 40; i++ {
		m = sendKey(m, keyDown)
	}
	if got := m.selectedName(); got != "skill-19" {
		t.Fatalf("bottom row %q, want skill-19", got)
	}
	view := m.View().Content
	if !strings.Contains(view, "skill-19") {
		t.Error("the cursor row did not render on a full page")
	}
	if !strings.Contains(view, "· vercel-labs/skills") {
		t.Error("group headers missing from the page")
	}
}

// stripANSI removes SGR escapes so tests can measure rendered widths.
func stripANSI(s string) string {
	var b strings.Builder
	inEscape := false
	for _, r := range s {
		switch {
		case inEscape:
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEscape = false
			}
		case r == '\x1b':
			inEscape = true
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// TestMatrixFitsNarrowTerminalWithEveryHarness pins the layout contract:
// with all six harnesses installed, the header names every column through
// its abbreviated label (never the full name, which is what would eat the
// width) and the widest rendered line stays inside the terminal width,
// even after arrowing to the last column.
func TestMatrixFitsNarrowTerminalWithEveryHarness(t *testing.T) {
	p := tuiHome(t)
	m := newTestModel(t, p)
	m2, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m = m2.(model)
	// Walk right to the last column so the cursor highlight is rendered.
	m = moveRight(m, colBob)

	view := m.View().Content
	lines := strings.Split(view, "\n")
	var header string
	for _, line := range lines {
		if strings.Contains(line, "oc") {
			header = stripANSI(line)
			break
		}
	}
	if header == "" {
		t.Fatal("no header line in the view")
	}
	for _, h := range m.harnesses {
		label := harnessLabel(h)
		if !m.writable[h] {
			label += "!"
		}
		if !strings.Contains(header, label) {
			t.Errorf("header missing the %s column label %q: %q", h, label, strings.TrimRight(header, " "))
		}
		if strings.Contains(header, h) && harnessLabel(h) != h {
			t.Errorf("header renders %s by full name; the abbreviation should carry the column", h)
		}
	}
	for i, line := range lines {
		if w := runeLen(stripANSI(line)); w > m.width {
			t.Errorf("line %d renders %d columns, over the %d-column terminal", i, w, m.width)
		}
	}
}

func TestQuitKeys(t *testing.T) {
	p := tuiHome(t)
	m := newTestModel(t, p)

	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'q'}); cmd == nil {
		t.Error("q did not quit")
	}
	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}); cmd == nil {
		t.Error("ctrl+c did not quit")
	}
	// While the filter holds text, q is a character, not a quit.
	m = sendKey(m, keySlash)
	m = typeText(m, "tdd")
	m = sendKey(m, tea.KeyPressMsg{Code: 'q', Text: "q"})
	if v := m.filter.Value(); !strings.Contains(v, "tddq") {
		t.Errorf("filter value %q, want the q appended", v)
	}
}

func TestStagingACustomSkillOnBobsCellTogglesTheLink(t *testing.T) {
	// Bob reaches a custom skill only through its managed link, so his
	// cell is toggleable for a custom even though he has no config write
	// side: the link's presence is the state.
	p := tuiHome(t)
	if _, err := fleetsync.Run(p); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(p.BobSkills(), "my-notes")

	m := newTestModel(t, p)
	m = selectSkill(m, "my-notes")
	m = moveRight(m, colBob)
	if got := m.cellState("my-notes", "bob"); got != harness.StateOn {
		t.Fatalf("bob=%s before staging, want on", got)
	}
	m = sendKey(m, keySpace) // on -> staging targets off
	if len(m.staged) != 1 {
		t.Fatalf("staged %d cells, want 1", len(m.staged))
	}
	m2, cmd := m.Update(keyEnter)
	m = m2.(model)

	st, err := state.Load(p.FleetStateFile())
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsDisabled("my-notes", "bob") {
		t.Error("state does not disable my-notes/bob")
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Error("bob link survived the staged disable")
	}
	m = settle(t, m, cmd)
	if got := findRow(t, m, "my-notes").States["bob"]; got != string(harness.StateAbsent) {
		t.Errorf("bob=%s after disable, want absent", got)
	}

	// An absent custom cell stages back on, recreating the link.
	m = selectSkill(m, "my-notes")
	m.col = colBob
	m = sendKey(m, keySpace)
	m2, cmd = m.Update(keyEnter)
	m = m2.(model)
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("bob link not restored: %v", err)
	}
	m = settle(t, m, cmd)
	if got := findRow(t, m, "my-notes").States["bob"]; got != string(harness.StateOn) {
		t.Errorf("bob=%s after re-enable, want on", got)
	}
}

// TestCheckResultFillsItsBadgeAndDropsSupersededRuns: a landed check sets its
// skill's badge and clears the pending mark. A result from a reload that has
// since been superseded is dropped.
func TestCheckResultFillsItsBadgeAndDropsSupersededRuns(t *testing.T) {
	m := newTestModel(t, tuiHome(t))
	name := m.rows[0].Name
	m.seq = 3
	m.checking = map[string]bool{name: true}
	outdated := true

	stale, _ := m.Update(checkMsg{seq: 2, result: snapshot.Result{Outdated: map[string]*bool{name: &outdated}}})
	if got := stale.(model); got.rows[0].Outdated != nil || !got.checking[name] {
		t.Fatalf("superseded result landed: badge %v, checking %v", got.rows[0].Outdated, got.checking)
	}

	landed, _ := m.Update(checkMsg{seq: 3, result: snapshot.Result{Outdated: map[string]*bool{name: &outdated}}})
	got := landed.(model)
	if got.rows[0].Outdated == nil || !*got.rows[0].Outdated {
		t.Errorf("badge = %v, want outdated", got.rows[0].Outdated)
	}
	if got.checking[name] {
		t.Error("landed skill is still marked pending")
	}
}

// TestPendingBadgeShowsEllipsisUntilChecked: a skill waiting on its
// background check shows the pending glyph, not the unknown mark, and the
// status line says checks are running.
func TestPendingBadgeShowsEllipsisUntilChecked(t *testing.T) {
	m := newTestModel(t, tuiHome(t))
	m.checking = map[string]bool{m.rows[0].Name: true}
	m.rows[0].Outdated = nil

	if v := m.View().Content; !strings.Contains(v, "…") || !strings.Contains(v, "checking updates…") {
		t.Errorf("pending view missing the pending glyph or status:\n%s", v)
	}
}

// hungNetwork is a GitHub that never answers until release closes. A launch
// that waited on it would never return.
type hungNetwork struct{ release <-chan struct{} }

func (h hungNetwork) Fresh(string, string, string) (outdated.TreeResponse, bool) {
	return outdated.TreeResponse{}, false
}

func (h hungNetwork) FetchTree(context.Context, string, string, string, string) (outdated.TreeResponse, error) {
	<-h.release
	return outdated.TreeResponse{}, errors.New("released")
}

func (h hungNetwork) Revalidate(context.Context, string, string, string) (outdated.TreeResponse, error) {
	<-h.release
	return outdated.TreeResponse{}, errors.New("released")
}

// TestLaunchDoesNotWaitOnGitHub: the first frame is built while GitHub never
// answers. prepare returns, and the repos the cache could not answer are
// marked pending for the background run.
func TestLaunchDoesNotWaitOnGitHub(t *testing.T) {
	p := tuiHome(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	prev := newTreeClient
	newTreeClient = func(*paths.Paths) outdated.CachedTreeClient { return hungNetwork{release: release} }
	t.Cleanup(func() { newTreeClient = prev })

	var m model
	var err error
	done := make(chan struct{})
	go func() {
		m, err = prepare(p, false)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("launch waited on GitHub")
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(m.checking) == 0 {
		t.Error("cold repos not marked pending for the background check")
	}
}

// TestFailedReloadStopsWaitingOnChecks: a reload that fails can never land
// its checks, so the skills it left pending stop waiting instead of showing
// the pending glyph until the next successful reload.
func TestFailedReloadStopsWaitingOnChecks(t *testing.T) {
	m := newTestModel(t, tuiHome(t))
	m.seq = 4
	m.phase = phaseRefreshing
	m.checking = map[string]bool{m.rows[0].Name: true}

	failed, _ := m.Update(snapshotMsg{seq: 4, err: errors.New("boom")})
	if got := failed.(model); len(got.checking) != 0 {
		t.Errorf("checking after a failed reload = %v, want none", got.checking)
	}
}

// TestWarningsWaitForTheChecks: a load's own warnings stay off the notice
// line while any skill is still checking, and land once the last check does,
// with repeated lines collapsed.
func TestWarningsWaitForTheChecks(t *testing.T) {
	m := newTestModel(t, tuiHome(t))
	if len(m.rows) < 2 {
		t.Fatal("fixture needs two skills")
	}
	first, second := m.rows[0].Name, m.rows[1].Name
	m.seq = 1
	m.checking = map[string]bool{first: true, second: true}
	m.checkWarnings = []string{"cannot check x", "update check failed", "update check failed"}

	mid, _ := m.Update(checkMsg{seq: 1, result: snapshot.Result{Outdated: map[string]*bool{first: nil}}})
	if got := mid.(model); strings.Contains(got.notice.text, "cannot check x") {
		t.Fatalf("warnings surfaced while %q was still checking: %q", second, got.notice.text)
	}

	done, _ := mid.Update(checkMsg{seq: 1, result: snapshot.Result{Outdated: map[string]*bool{second: nil}}})
	got := done.(model)
	if !strings.Contains(got.notice.text, "cannot check x") {
		t.Errorf("warnings never surfaced: %q", got.notice.text)
	}
	if n := strings.Count(got.notice.text, "update check failed"); n != 1 {
		t.Errorf("repeated warning shown %d times, want once: %q", n, got.notice.text)
	}
}

// TestReleaseCheckKeepsTheStatusLineChecking: the Releases footer check counts
// as a running check, so the status line stays up until it lands.
func TestReleaseCheckKeepsTheStatusLineChecking(t *testing.T) {
	m := newTestModel(t, tuiHome(t))
	m.releasing = true
	if v := m.View().Content; !strings.Contains(v, "checking updates…") {
		t.Fatalf("status line not checking while the release check runs:\n%s", v)
	}

	landed, _ := m.Update(releaseMsg{})
	if v := landed.(model).View().Content; strings.Contains(v, "checking updates…") {
		t.Errorf("status line still checking after the release check landed:\n%s", v)
	}
}

func TestArchiveKeyAsksThenArchivesTheCustomRow(t *testing.T) {
	p := tuiHome(t)
	copies, err := customs.CustomCopies(p, "my-notes")
	if err != nil || len(copies) != 1 {
		t.Fatalf("my-notes copies: %v (%d found)", err, len(copies))
	}
	source := filepath.Join(copies[0].Home, "my-notes")
	archived := filepath.Join(filepath.Dir(copies[0].Home), "archived", "my-notes")
	m := newTestModel(t, p)

	// A asks first: the prompt names the copy, and nothing moves until y.
	m = sendKey(m, keyA)
	if !strings.Contains(m.notice.text, "y confirms") || !strings.Contains(m.notice.text, source) {
		t.Fatalf("A on a custom row: notice %q, want a confirmation naming %s", m.notice.text, source)
	}
	requireExists(t, source, "custom copy")
	requireMissing(t, archived, "archived copy")

	// Any key but y cancels, and changes nothing.
	m = sendKey(m, keyN)
	if m.notice.text != "archive cancelled" {
		t.Errorf("cancel notice: %q", m.notice.text)
	}
	requireExists(t, source, "custom copy after cancel")
	requireMissing(t, archived, "archived copy after cancel")
	requireMissing(t, p.FleetStateFile(), "state file")

	// A refusal from the core shows on the row it names.
	writeSkillDir(t, filepath.Dir(archived), "my-notes", "An earlier archive.")
	m = sendKey(m, keyA)
	m2, _ := m.Update(keyY)
	m = m2.(model)
	if view := stripANSI(m.View().Content); !strings.Contains(view, "already exists") {
		t.Errorf("refusal missing from the row:\n%s", view)
	}
	requireExists(t, source, "custom copy after refusal")
	if err := os.RemoveAll(archived); err != nil {
		t.Fatal(err)
	}

	// An installed row gets a notice and nothing else.
	m = selectSkill(m, "tdd")
	m = sendKey(m, keyA)
	if !strings.Contains(m.notice.text, "skills CLI") {
		t.Errorf("installed row notice: %q", m.notice.text)
	}
	requireExists(t, filepath.Join(p.SkillsStore(), "tdd"), "installed copy")

	// Confirming archives the displayed copy and refreshes the list.
	m = selectSkill(m, "my-notes")
	m = sendKey(m, keyA)
	m2, cmd := m.Update(keyY)
	m = settle(t, m2.(model), cmd)
	requireMissing(t, source, "custom copy after archive")
	requireExists(t, archived, "archived copy")
	for _, r := range m.rows {
		if r.Name == "my-notes" {
			t.Error("my-notes still listed after archive")
		}
	}
	if !strings.Contains(m.notice.text, `archived "my-notes"`) {
		t.Errorf("archive notice: %q", m.notice.text)
	}

	// While the filter has focus, A is text.
	m = sendKey(m, keySlash)
	m = typeText(m, "A")
	if m.filter.Value() != "A" || m.notice.text != "" {
		t.Errorf("A in the filter: value %q, notice %q", m.filter.Value(), m.notice.text)
	}
	m = sendKey(m, keyEsc)

	m = sendKey(m, keyHelp)
	if help := stripANSI(m.helpOverlay()); !strings.Contains(help, "A              archive the selected custom skill") {
		t.Errorf("help overlay missing the A key:\n%s", help)
	}
}
