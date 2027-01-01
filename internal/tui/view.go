// The view: banner (unless quiet), status bar, filter line, the skill ×
// harness matrix with group headers, a notice line, and the key hints.
// Rendering only — every piece of data comes from the model, which gets it
// from the core.
package tui

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/zzacong/fleet/internal/harness"
	"github.com/zzacong/fleet/internal/snapshot"
)

// layout is the matrix's column math, computed once per frame so rows and
// the column header stay aligned.
type layout struct {
	width int
	nameW int
	descW int
	cellW []int // per-harness column widths
}

const (
	minCellW     = 3  // state columns never narrow below one padded glyph
	descCap      = 60 // the description yields long before the screen edge
	cellGap      = "  "
	inlineIndent = 4 // a refusal under a row sits this far in from the left
)

// harnessAbbrev maps harness names to the short labels the matrix header
// renders. Names are state keys everywhere else — this only shrinks the
// column header, so ten-plus columns still fit a normal terminal. A
// harness without an entry renders its full name.
var harnessAbbrev = map[string]string{
	"opencode":    "oc",
	"codex":       "cx",
	"claude":      "cl",
	"cursor":      "gb",
	"antigravity": "agy",
	"grok":        "gr",
}

// harnessLabel is the header label for one harness.
func harnessLabel(h string) string {
	if a, ok := harnessAbbrev[h]; ok {
		return a
	}
	return h
}

// harnessLegend renders one row per abbreviation for the help overlay,
// sorted so the list is stable between frames.
func harnessLegend() []string {
	names := make([]string, 0, len(harnessAbbrev))
	for name := range harnessAbbrev {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, harnessAbbrev[name]+" = "+harness.DisplayName(harness.Harness(name)))
	}
	return parts
}

func (m model) layout() layout {
	l := layout{width: max(m.width, 40)}

	l.nameW = 8
	for _, r := range m.filtered() {
		if n := runeLen(r.Name); n > l.nameW && n <= 30 {
			l.nameW = n
		}
	}

	for _, h := range m.harnesses {
		label := harnessLabel(h)
		if !m.writable[h] {
			label += "!" // flagged: no config off switch, see the help
		}
		l.cellW = append(l.cellW, max(runeLen(label), minCellW))
	}

	// glyph + mark + space, name + space, badge + two spaces, cells joined
	// by two-space gaps. The description gets whatever is left — capped so
	// the cells stay near the names on wide terminals — and is dropped
	// entirely on narrow terminals: the cells matter more.
	used := 3 + l.nameW + 1 + 3
	for _, w := range l.cellW {
		used += w + runeLen(cellGap)
	}
	l.descW = max(0, l.width-used-1)
	l.descW = min(l.descW, descCap)
	if l.descW < 8 {
		l.descW = 0
	}
	return l
}

const footerText = "space toggle   ←/→ harness   enter apply staged   u update all   U update one   / filter   r refresh   ? help   q quit"

// visibleRows is the body's row budget: everything else is fixed chrome.
// The notice line and footer can wrap to multiple lines, so the body shrinks
// to keep both visible.
func (m model) visibleRows() int {
	noticeH := m.noticeHeight()
	footerH := m.footerHeight()
	fixed := 3 + noticeH + footerH // status, filter, column header + notice + footer
	if !m.quiet {
		fixed += len(bannerLines())
	}
	return max(1, m.height-fixed)
}

// noticeHeight is how many terminal lines the notice occupies after wrapping.
func (m model) noticeHeight() int {
	if m.phase == phaseUpdating {
		return 1
	}
	if m.phase == phaseRefreshing {
		return 1
	}
	if m.notice.text == "" {
		return 1 // blank line when no notice
	}
	return len(wrapLines(m.notice.text, m.width))
}

func (m model) footerHeight() int {
	if m.width <= 0 {
		return 1
	}
	return len(wrapLines(footerText, m.width))
}

func (m model) View() tea.View {
	if m.helpOpen {
		v := tea.NewView(m.helpOverlay())
		v.AltScreen = true
		return v
	}

	var b strings.Builder
	if !m.quiet {
		for _, line := range bannerLines() {
			b.WriteString(line + "\n")
		}
	}
	b.WriteString(m.statusLine() + "\n")
	b.WriteString(m.filterLine() + "\n")
	b.WriteString(m.columnHeaderLine() + "\n")

	// The body: filtered rows in snapshot order (custom first, then by
	// source repo), a dim header line whenever the group changes. Headers
	// spend the same line budget the scroll math accounts for (endFrom),
	// so the cursor row always renders.
	fs := m.filtered()
	budget := m.visibleRows()
	lines := 0
	prev := ""
	for i := m.offset; i < m.endFrom(m.offset); i++ {
		g := groupOf(fs[i])
		inline := m.inlineLines(fs[i])
		if g != prev && lines+2+len(inline) <= budget {
			b.WriteString(groupHeader(g) + "\n")
			lines++
			prev = g
		}
		b.WriteString(m.renderRow(fs[i], i == m.row) + "\n")
		lines++
		for _, l := range inline {
			b.WriteString(strings.Repeat(" ", inlineIndent) + styErr.Render(l) + "\n")
			lines++
		}
	}
	for ; lines < budget; lines++ {
		b.WriteString("\n")
	}

	b.WriteString(m.noticeLine() + "\n")
	b.WriteString(m.footer())

	v := tea.NewView(b.String())
	v.AltScreen = true
	return v
}

// endFrom returns the first row index at or after start that does not fit
// in the body's line budget, counting group headers and any refusal drawn
// under a row. The view and the scroll math share it, so a cursor the scroll
// math considers visible is one the view actually renders.
func (m model) endFrom(start int) int {
	fs := m.filtered()
	budget := m.visibleRows()
	lines, prev := 0, ""
	for i := start; i < len(fs); i++ {
		g := groupOf(fs[i])
		rows := 1 + len(m.inlineLines(fs[i]))
		need := rows
		header := g != prev && lines+1+rows <= budget
		if header {
			need++ // the group header line
		}
		if lines+need > budget {
			return i
		}
		lines += need
		if header {
			prev = g
		}
	}
	return len(fs)
}

// inlineLines wraps the refusal drawn under row r, or returns none when the
// refusal belongs to another row.
func (m model) inlineLines(r snapshot.SkillRow) []string {
	if m.inlineErr.text == "" || m.inlineErr.skill != r.Name {
		return nil
	}
	return wrapLines(m.inlineErr.text, m.width-inlineIndent)
}

// groupOf names the section a row renders under.
func groupOf(r snapshot.SkillRow) string {
	switch {
	case r.Custom:
		return "custom"
	case r.Source == "":
		return "installed"
	default:
		return r.Source
	}
}

func groupHeader(group string) string {
	return styDim.Render("· " + group)
}

// statusLine: total, installed, custom, outdated — plus a note while
// background update checks are pending and the staged count when something
// is staged, per the prototype spec.
func (m model) statusLine() string {
	installed, custom, outdated := 0, 0, 0
	for _, r := range m.rows {
		if r.Custom {
			custom++
		} else {
			installed++
		}
		if r.Outdated != nil && *r.Outdated {
			outdated++
		}
	}
	line := styBold.Render("fleet") + styDim.Render(" · ") +
		fmt.Sprintf("%d skills · %d installed · %d custom · %d outdated", len(m.rows), installed, custom, outdated)
	if len(m.checking) > 0 || m.releasing {
		line += styDim.Render(" · checking updates…")
	}
	if n := len(m.staged); n > 0 {
		line += styDim.Render(" · ") + styStaged.Render(fmt.Sprintf("%d staged", n))
	}
	return line
}

func (m model) filterLine() string {
	prefix := styDim.Render("/")
	if !m.filterFocus && m.filter.Value() == "" {
		return prefix + " " + styDim.Render("filter")
	}
	return prefix + " " + m.filter.View()
}

// columnHeaderLine labels the harness columns. The ! marks harnesses
// without a config per-skill off switch (Grok Build desktop/Cursor, IBM
// Bob) — a stored skill can't be toggled there, though a custom toggles
// through its link; long names render abbreviated, keyed in the help overlay.
func (m model) columnHeaderLine() string {
	l := m.layout()
	prefix := 3 + l.nameW + 1 + 3 // glyph, mark, space; name, space; badge, two spaces
	if l.descW > 0 {
		prefix += l.descW + 1
	}
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", prefix))
	for i, h := range m.harnesses {
		if i > 0 {
			b.WriteString(cellGap)
		}
		label := harnessLabel(h)
		sty := styDim
		if !m.writable[h] {
			label += "!"
			sty = styNowrite
		}
		if i == m.col {
			sty = sty.Bold(true).Faint(false) // the column ←/→ moves to
		}
		b.WriteString(sty.Render(pad(label, l.cellW[i])))
	}
	return b.String()
}

// renderRow draws one matrix row. The leading glyph is the selected
// harness cell's current state — the thing space flips; a yellow *
// after it marks the row as holding staged changes. Staged cells show
// their target state in yellow.
func (m model) renderRow(r snapshot.SkillRow, selected bool) string {
	l := m.layout()

	glyph, glyphSty := "·", styDim
	if len(m.harnesses) > 0 {
		switch m.cellState(r.Name, m.harnesses[m.col]) {
		case harness.StateOn:
			glyph, glyphSty = "●", styOn
		case harness.StateOff:
			glyph, glyphSty = "○", styOff
		default:
			glyph, glyphSty = "-", styAbsent
		}
	}

	mark := " "
	if m.rowStaged(r.Name) {
		mark = styStaged.Render("*")
	}

	line := glyphSty.Render(glyph) + mark + " " +
		pad(truncate(r.Name, l.nameW), l.nameW) + " "

	if l.descW > 0 {
		line += pad(truncate(r.Description, l.descW), l.descW) + " "
	}

	switch {
	case m.checking[r.Name]:
		line += styDim.Render("…") // a background check is still deciding this badge
	case r.Outdated == nil:
		line += styDim.Render("?")
	case *r.Outdated:
		line += styStaged.Render("↑")
	default:
		line += styGood.Render("✓")
	}
	line += "  " + m.renderCells(r, l)

	if selected {
		line = stySelected.Width(l.width).Render(line)
	}
	return line
}

// renderCells draws one row's harness cells, left to right in column
// order: the current state, or the staged target in yellow. The selected
// column — the one ←/→ moves and space flips — renders reversed so the
// cursor is always visible. Cells in a column without a write side render
// faint — fleet cannot change them.
func (m model) renderCells(r snapshot.SkillRow, l layout) string {
	var b strings.Builder
	for i, h := range m.harnesses {
		if i > 0 {
			b.WriteString(cellGap)
		}
		var label string
		var sty lipgloss.Style
		linkCustom := m.linkToggle[h] && r.Custom
		switch {
		case m.hasStaged(r.Name, h):
			glyph := "○"
			if m.staged[cellKey{skill: r.Name, harness: h}] {
				glyph = "●"
			}
			label, sty = glyph, styStaged
		case !m.writable[h] && !linkCustom:
			label, sty = "●", styNowrite
		default:
			switch m.cellState(r.Name, h) {
			case harness.StateOn:
				label, sty = "●", styOn
			case harness.StateOff:
				label, sty = "○", styOff
			default:
				label, sty = "-", styAbsent
			}
		}
		if i == m.col {
			sty = sty.Reverse(true)
		}
		b.WriteString(sty.Render(center(label, l.cellW[i])))
	}
	return b.String()
}

// rowStaged reports whether the row holds any staged change.
func (m model) rowStaged(name string) bool {
	for k := range m.staged {
		if k.skill == name {
			return true
		}
	}
	return false
}

// hasStaged reports whether one cell is staged.
func (m model) hasStaged(skill, harnessName string) bool {
	_, ok := m.staged[cellKey{skill: skill, harness: harnessName}]
	return ok
}

func (m model) noticeLine() string {
	if m.phase == phaseUpdating {
		if m.updateTarget != "" {
			return styDim.Render(fmt.Sprintf("updating %q…", m.updateTarget))
		}
		return styDim.Render("updating all skills…")
	}
	if m.phase == phaseRefreshing {
		return styDim.Render("refreshing…")
	}
	if m.notice.text == "" {
		return ""
	}
	lines := wrapLines(m.notice.text, m.width)
	var sty lipgloss.Style
	switch m.notice.kind {
	case noticeErr:
		sty = styErr
	case noticeGood:
		sty = styGood
	default:
		sty = styStaged
	}
	for i, l := range lines {
		lines[i] = sty.Render(l)
	}
	return strings.Join(lines, "\n")
}

func (m model) footer() string {
	lines := wrapLines(footerText, m.width)
	for i, l := range lines {
		lines[i] = styDim.Render(l)
	}
	return strings.Join(lines, "\n")
}

func (m model) helpOverlay() string {
	rows := []string{
		"keybindings",
		"",
		"j / k, ↑ / ↓   move selection",
		"h / l, ← / →   move harness column",
		"space          stage/unstage the selected cell",
		"enter          apply staged changes (state file, then sync)",
		"u              update all installed skills (skills update, then sync)",
		"U              update the selected skill (skills update <skill>, then sync)",
		"A              archive the selected custom skill",
		"esc            discard staged, clear filter, or close this help",
		"/              focus filter",
		"r              refresh",
		"?              toggle this help",
		"q              quit (ignored while the filter holds text)",
		"",
		"columns",
		"",
	}
	rows = append(rows, harnessLegend()...)
	rows = append(rows,
		"",
		"notes",
		"",
		"Grok Build (Cursor) and IBM Bob have no config off switch — a stored",
		"skill can't be toggled there, but a custom skill toggles via its link.",
		"some harnesses pick up config changes on their next session",
		"(opencode has no live reload).",
	)
	// Wrap long rows to the available inner width so the legend and
	// key descriptions never get horizontally truncated on narrow terminals.
	availW := m.width - 6 // border (2) + padding (4)
	if availW < 20 {
		availW = 20
	}
	// Keep the box from stretching absurdly wide on large screens.
	if availW > 60 {
		availW = 60
	}
	var wrapped []string
	for _, r := range rows {
		if r == "" || r == "keybindings" || r == "columns" || r == "notes" {
			wrapped = append(wrapped, r)
			continue
		}
		if runeLen(r) <= availW {
			wrapped = append(wrapped, r)
		} else {
			wrapped = append(wrapped, wrapLines(r, availW)...)
		}
	}
	content := strings.Join(wrapped, "\n")
	box := styHelpBox.Render(content)
	// When the terminal is too short to center the box, top-align so the
	// bottom legend/notes remain readable instead of being clipped equally
	// on top and bottom.
	if lipgloss.Height(box) > m.height {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Top, box)
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

// ---- text helpers ----

func runeLen(s string) int { return len([]rune(s)) }

// pad right-pads s with spaces to w runes.
func pad(s string, w int) string {
	if n := runeLen(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

// center pads s with spaces on both sides so a glyph sits mid-column.
func center(s string, w int) string {
	n := runeLen(s)
	if n >= w {
		return s
	}
	left := (w - n) / 2
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", w-n-left)
}

// truncate shortens s to at most w runes, marking the cut with an ellipsis.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	if w == 1 {
		return "…"
	}
	return string(r[:w-1]) + "…"
}

// wrapLines word-wraps s to at most w runes per line, hard-breaking words
// that exceed w. It returns at least one line for non-empty s so the caller
// can render the notice without truncation.
func wrapLines(s string, w int) []string {
	if w <= 0 {
		return []string{s}
	}
	if runeLen(s) <= w {
		return []string{s}
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{s}
	}
	var lines []string
	var cur strings.Builder
	curLen := 0
	flush := func() {
		if curLen > 0 {
			lines = append(lines, cur.String())
			cur.Reset()
			curLen = 0
		}
	}
	for _, word := range words {
		wl := runeLen(word)
		if wl > w {
			// Hard-break an overlong word.
			flush()
			runes := []rune(word)
			for len(runes) > 0 {
				n := min(w, len(runes))
				lines = append(lines, string(runes[:n]))
				runes = runes[n:]
			}
			continue
		}
		if curLen == 0 {
			cur.WriteString(word)
			curLen = wl
			continue
		}
		if curLen+1+wl <= w {
			cur.WriteString(" ")
			cur.WriteString(word)
			curLen += 1 + wl
		} else {
			flush()
			cur.WriteString(word)
			curLen = wl
		}
	}
	flush()
	if len(lines) == 0 {
		return []string{s}
	}
	return lines
}
