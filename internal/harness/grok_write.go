// The Grok Build TUI write side: [skills] disabled in ~/.grok/config.toml.
// TOML has no comment-preserving encoder, so fleet edits at the line level.
// It only rewrites a single-line disabled = ["a", "b"] array; other shapes
// still read correctly but are flagged rather than reformatted.

package harness

import (
	"regexp"
	"strings"
)

// CanProject implements Adapter: [skills] disabled is a config lever.
func (a *GrokAdapter) CanProject() bool { return true }

// Project implements Adapter.
func (a *GrokAdapter) Project(writes []SkillWrite) (WriteReport, error) {
	rep := WriteReport{}
	if err := validateNames(writes); err != nil {
		return rep, err
	}

	read, err := a.Read(writeNames(writes))
	if err != nil {
		return WriteReport{}, err
	}

	src, err := readConfig(a.home.GrokConfig())
	if err != nil {
		return WriteReport{}, err
	}
	origSrc := src

	for _, w := range writes {
		if w.Dormant {
			continue // installed nowhere: leave any existing entry, write none
		}
		before := read.States[w.Name]
		doc := grokParseDoc(src)
		switch w.State {
		case StateOff:
			if before == StateOff {
				if !doc.editable {
					rep.Flags = append(rep.Flags, Flag{Skill: w.Name, Message: "still disabled by a skills.disabled entry fleet doesn't manage — left alone"})
				}
				continue
			}
			switch {
			case doc.disabledLine >= 0:
				if !doc.editable {
					rep.Flags = append(rep.Flags, Flag{Skill: w.Name, Message: "skills.disabled uses a shape fleet doesn't manage — left alone"})
					continue
				}
				tokens := append(append([]grokToken(nil), doc.tokens...), grokToken{raw: grokQuote(w.Name), name: w.Name})
				src = grokRewriteDisabled(src, doc, tokens)
			case doc.header >= 0:
				src = strings.Join(grokInsertLine(doc.lines, doc.header+1, `disabled = [`+grokQuote(w.Name)+`]`), "\n")
			default:
				src = grokAppendSkillsTable(src, w.Name)
			}
			rep.Changed = append(rep.Changed, Change{Skill: w.Name, From: before, To: StateOff})
		case StateOn:
			if before != StateOff {
				continue
			}
			if !doc.editable {
				rep.Flags = append(rep.Flags, Flag{Skill: w.Name, Message: "still disabled by a skills.disabled entry fleet doesn't manage — left alone"})
				continue
			}
			var kept []grokToken
			removed := false
			for _, tok := range doc.tokens {
				if tok.name == w.Name {
					removed = true
					continue
				}
				kept = append(kept, tok)
			}
			if !removed {
				continue
			}
			if len(kept) == 0 {
				src = grokRemoveDisabled(src, doc)
			} else {
				src = grokRewriteDisabled(src, doc, kept)
			}
			rep.Changed = append(rep.Changed, Change{Skill: w.Name, From: StateOff, To: StateOn})
		}
	}

	disabled, ignore, err := grokConfigLists([]byte(src))
	if err != nil {
		return WriteReport{}, err
	}
	flagUnmanagedGrok(disabled, writes, &rep)
	if len(ignore) > 0 {
		flagForeign(&rep, "skills.ignore hides paths fleet doesn't manage")
	}

	if !allPreview(writes) {
		if err := writeIfChanged(a.home.GrokConfig(), origSrc, src); err != nil {
			return WriteReport{}, err
		}
	}
	return rep, nil
}

// CheckDisabledConfig parses the Grok config without changing it, so
// archive can refuse a malformed file before it moves any skill.
func (a *GrokAdapter) CheckDisabledConfig() error {
	src, err := readConfig(a.home.GrokConfig())
	if err != nil {
		return err
	}
	_, _, err = grokConfigLists([]byte(src))
	return err
}

// RemoveDisabled deletes name from a single-line [skills] disabled array,
// dropping the line (and an otherwise empty table) when it was the last
// entry. A multi-line or non-editable shape is left alone. Project only
// writes disabled entries for names still in state, so archive needs this.
func (a *GrokAdapter) RemoveDisabled(name string) error {
	src, err := readConfig(a.home.GrokConfig())
	if err != nil {
		return err
	}
	orig := src
	if strings.TrimSpace(src) == "" {
		return nil
	}
	doc := grokParseDoc(src)
	if doc.disabledLine < 0 || !doc.editable {
		return nil
	}
	var kept []grokToken
	removed := false
	for _, tok := range doc.tokens {
		if tok.name == name {
			removed = true
			continue
		}
		kept = append(kept, tok)
	}
	if !removed {
		return nil
	}
	if len(kept) == 0 {
		src = grokRemoveDisabled(src, doc)
	} else {
		src = grokRewriteDisabled(src, doc, kept)
	}
	return writeIfChanged(a.home.GrokConfig(), orig, src)
}

// flagUnmanagedGrok reports disabled entries no write covers.
func flagUnmanagedGrok(disabled []string, writes []SkillWrite, rep *WriteReport) {
	written := writeNameSet(writes)
	seen := map[string]bool{}
	for _, name := range disabled {
		if name == "" || written[name] || seen[name] {
			continue
		}
		seen[name] = true
		flagNotTracked(rep, name)
	}
}

var (
	grokSkillsHeader = regexp.MustCompile(`^\s*\[\s*skills\s*\]\s*(?:#.*)?$`)
	grokKeyLineRe    = regexp.MustCompile(`^\s*disabled\s*=`)
)

type grokToken struct {
	raw  string
	name string
}

// grokDoc is the line-level view of one config: the [skills] section and a
// single-line disabled array the write side may edit.
type grokDoc struct {
	lines        []string
	header       int // -1 when no [skills] table
	sectionEnd   int
	disabledLine int // -1 when no disabled key in the table
	editable     bool
	prefix       string
	suffix       string
	tokens       []grokToken
}

func grokParseDoc(src string) *grokDoc {
	doc := &grokDoc{lines: strings.Split(src, "\n"), header: -1, disabledLine: -1}
	for i, line := range doc.lines {
		if grokSkillsHeader.MatchString(line) {
			doc.header = i
			break
		}
	}
	if doc.header < 0 {
		return doc
	}
	doc.sectionEnd = len(doc.lines)
	for i := doc.header + 1; i < len(doc.lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(doc.lines[i]), "[") {
			doc.sectionEnd = i
			break
		}
	}
	for i := doc.header + 1; i < doc.sectionEnd; i++ {
		if !grokKeyLineRe.MatchString(doc.lines[i]) {
			continue
		}
		doc.disabledLine = i
		prefix, suffix, tokens, ok := grokParseDisabledLine(doc.lines[i])
		if ok {
			doc.editable = true
			doc.prefix, doc.suffix, doc.tokens = prefix, suffix, tokens
		}
		break
	}
	return doc
}

// grokParseDisabledLine parses one single-line `disabled = ["a", "b"]`
// assignment, preserving the raw spelling of each string token plus the
// prefix and trailing comment so an edit touches only the array contents.
func grokParseDisabledLine(line string) (prefix, suffix string, tokens []grokToken, ok bool) {
	i := 0
	skip := func() {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
	}
	skip()
	if !strings.HasPrefix(line[i:], "disabled") {
		return "", "", nil, false
	}
	i += len("disabled")
	skip()
	if i >= len(line) || line[i] != '=' {
		return "", "", nil, false
	}
	i++
	skip()
	if i >= len(line) || line[i] != '[' {
		return "", "", nil, false
	}
	bracket := i
	prefix = line[:bracket]
	i++

	for {
		skip()
		if i >= len(line) {
			return "", "", nil, false // multi-line array: read-only for fleet
		}
		if line[i] == ']' {
			suffix = line[i+1:]
			trimmed := strings.TrimSpace(suffix)
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				return "", "", nil, false
			}
			return prefix, suffix, tokens, true
		}
		start := i
		var name string
		switch line[i] {
		case '"':
			i++
			escaped := false
			closed := false
			for i < len(line) {
				c := line[i]
				if escaped {
					escaped = false
					i++
					continue
				}
				if c == '\\' {
					escaped = true
					i++
					continue
				}
				if c == '"' {
					raw := line[start : i+1]
					decoded, valid := jsonString(raw)
					if !valid {
						return "", "", nil, false
					}
					name = decoded
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return "", "", nil, false
			}
		case '\'':
			i++
			for i < len(line) && line[i] != '\'' {
				i++
			}
			if i >= len(line) {
				return "", "", nil, false
			}
			name = line[start+1 : i]
			i++
		default:
			return "", "", nil, false
		}
		tokens = append(tokens, grokToken{raw: line[start:i], name: name})
		skip()
		if i < len(line) && line[i] == ',' {
			i++
			continue
		}
		if i < len(line) && line[i] == ']' {
			continue
		}
		return "", "", nil, false
	}
}

func grokRewriteDisabled(src string, doc *grokDoc, tokens []grokToken) string {
	raws := make([]string, len(tokens))
	for i, tok := range tokens {
		raws[i] = tok.raw
	}
	lines := append([]string(nil), doc.lines...)
	lines[doc.disabledLine] = doc.prefix + "[" + strings.Join(raws, ", ") + "]" + doc.suffix
	return strings.Join(lines, "\n")
}

// grokRemoveDisabled deletes the disabled assignment; if the [skills]
// table then holds nothing but blank lines, it goes too.
func grokRemoveDisabled(src string, doc *grokDoc) string {
	lines := append([]string(nil), doc.lines...)
	lines = append(lines[:doc.disabledLine], lines[doc.disabledLine+1:]...)
	sectionEnd := doc.sectionEnd - 1
	onlyBlank := true
	for i := doc.header + 1; i < sectionEnd; i++ {
		if strings.TrimSpace(lines[i]) != "" {
			onlyBlank = false
			break
		}
	}
	if onlyBlank {
		lines = append(lines[:doc.header], lines[doc.header+1:]...)
	}
	return strings.Join(lines, "\n")
}

func grokInsertLine(lines []string, at int, line string) []string {
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:at]...)
	out = append(out, line)
	out = append(out, lines[at:]...)
	return out
}

func grokAppendSkillsTable(src, name string) string {
	if strings.TrimSpace(src) == "" {
		return "[skills]\ndisabled = [" + grokQuote(name) + "]\n"
	}
	out := src
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	if !strings.HasSuffix(out, "\n\n") {
		out += "\n"
	}
	return out + "[skills]\ndisabled = [" + grokQuote(name) + "]\n"
}

func grokQuote(s string) string { return codexQuote(s) }
