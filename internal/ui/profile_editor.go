package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/codeeditor"
	"github.com/vivaui/viva/window"

	"shine/internal/config"
)

var yamlCodeOptions = text.CodeOptions{
	TabWidth:    2,
	HardTabs:    false,
	AutoIndent:  true,
	AutoClose:   true,
	IndentAfter: ":{[(",
	LineComment: "#",
}

func (m *Model) initProfileEditor() {
	m.EditDoc = text.NewEditor("")
	m.EditDoc.SetCode(yamlCodeOptions)

	m.EditCode.Document = m.EditDoc
	m.EditCode.Snapshot = components.CodeEditorSnapshot{
		LineNumbers:   true,
		CurrentLine:   true,
		MatchBrackets: true,
		TabWidth:      2,
		Language:      "yaml",
		Highlight:     m.highlightYAML,
	}
	m.EditCode.Key = m.handleEditCodeKey
	m.EditCode.Pointer = m.handleEditCodePointer
	m.EditCode.Text = func(_ window.TextInputContext) *window.TextInput {
		return &window.TextInput{
			Editor:             m.EditDoc,
			HideNativeOverlays: true,
		}
	}

	m.EditFind.Snapshot = components.FindBarSnapshot{
		Find: components.InputSnapshot{
			ID:          codeeditor.Shown,
			Label:       "Find in YAML",
			Placeholder: "Find...",
		},
		Replacement: components.InputSnapshot{
			ID:          codeeditor.Shown,
			Label:       "Replace in YAML",
			Placeholder: "Replace...",
		},
		PreviousID:      codeeditor.Shown,
		NextID:          codeeditor.Shown,
		CloseID:         codeeditor.Shown,
		MatchCaseID:     codeeditor.Shown,
		WholeWordID:     codeeditor.Shown,
		RegexpID:        codeeditor.Shown,
		ToggleReplaceID: codeeditor.Shown,
		ReplaceOneID:    codeeditor.Shown,
		ReplaceAllID:    codeeditor.Shown,
		Labels: components.FindBarLabels{
			Previous:      "Previous match",
			Next:          "Next match",
			Close:         "Close find bar",
			MatchCase:     "Match case",
			WholeWord:     "Whole word",
			Regexp:        "Regular expression",
			ToggleReplace: "Toggle replace",
			ReplaceOne:    "Replace",
			ReplaceAll:    "Replace all",
		},
		ReplaceOneText: "Replace",
		ReplaceAllText: "All",
	}
	m.EditFind.Key = m.handleEditFindKey
	m.EditFind.Pointer = m.handleEditFindPointer
	m.EditFind.Text = m.handleEditFindText
}

func (m *Model) openProfileEditor(id, name, content string) {
	m.EditProfileID = id
	m.EditProfileName = name
	m.EditYAML = content
	m.EditDoc = text.NewEditor(content)
	m.EditDoc.SetCode(yamlCodeOptions)
	m.EditDoc.SetSavePoint()
	m.EditCode.Document = m.EditDoc
	m.EditCode.Code.SetScrollX(0)
	m.EditCode.Code.SetScrollY(0)
	m.EditFindOpen = false
	m.EditFind.Snapshot.Replacing = false
	m.EditModalOpen = true
}

func (m *Model) syncProfileEditorSnapshots() {
	if m.EditDoc == nil {
		return
	}
	value := m.EditDoc.String()
	m.EditYAML = value
	m.EditCode.Document = m.EditDoc
	m.EditCode.Snapshot.LineNumbers = true
	m.EditCode.Snapshot.CurrentLine = true
	m.EditCode.Snapshot.MatchBrackets = true
	m.EditCode.Snapshot.TabWidth = 2
	m.EditCode.Snapshot.Language = "yaml"
	m.EditCode.Snapshot.Highlight = m.highlightYAML

	if m.EditFindOpen {
		m.EditFindSession.Update(value)
		matches := m.EditFindSession.Matches()
		marks := make([]text.Span, len(matches))
		for i, mt := range matches {
			marks[i] = text.Span{Start: mt.Start, End: mt.End}
		}
		m.EditCode.Snapshot.Marks = marks
		cur, total := m.EditFindSession.Position(m.EditDoc)
		if cur > 0 && cur <= len(matches) {
			mt := matches[cur-1]
			m.EditCode.Snapshot.CurrentMark = text.Span{Start: mt.Start, End: mt.End}
		} else {
			m.EditCode.Snapshot.CurrentMark = text.Span{}
		}

		snap := &m.EditFind.Snapshot
		snap.Find.Value = m.EditFindSession.Query.String()
		snap.Find.Focused = m.editFindFocus == m.EditFind.Parts().At(codeeditor.PartFind)
		snap.Replacement.Value = m.EditFindSession.Replacement.String()
		snap.Replacement.Focused = m.editFindFocus == m.EditFind.Parts().At(codeeditor.PartReplacement)
		snap.MatchCase = m.EditFindSession.Options.CaseSensitive
		snap.WholeWord = m.EditFindSession.Options.WholeWord
		snap.Regexp = m.EditFindSession.Options.Regexp
		switch {
		case m.EditFindSession.Empty():
			snap.Status = ""
			snap.NoResults = false
			snap.Disabled = true
		case m.EditFindSession.Err() != nil:
			snap.Status = "Invalid regex"
			snap.NoResults = true
			snap.Disabled = true
		case total == 0:
			snap.Status = "No results"
			snap.NoResults = true
			snap.Disabled = true
		default:
			suffix := ""
			if m.EditFindSession.Truncated() {
				suffix = "+"
			}
			snap.Status = fmt.Sprintf("%d of %d%s", cur, total, suffix)
			snap.NoResults = false
			snap.Disabled = false
		}
	} else {
		m.EditCode.Snapshot.Marks = nil
		m.EditCode.Snapshot.CurrentMark = text.Span{}
	}
}

func (m *Model) openFindBar(replacing bool) {
	m.EditFindOpen = true
	if replacing {
		m.EditFind.Snapshot.Replacing = true
	}
	if m.EditDoc != nil {
		sel := m.EditDoc.Selection()
		if sel.Start != sel.End {
			start, end := m.EditDoc.ByteOffset(sel.Start), m.EditDoc.ByteOffset(sel.End)
			if start > end {
				start, end = end, start
			}
			val := m.EditDoc.String()
			if start >= 0 && end <= len(val) {
				selected := val[start:end]
				if !strings.ContainsAny(selected, "\r\n") && len(selected) <= 120 {
					m.EditFindSession.Query.SetSelection(text.Range{Start: 0, End: m.EditFindSession.Query.RuneCount()})
					m.EditFindSession.Query.Insert(selected)
				}
			}
		}
		m.EditFindSession.Update(m.EditDoc.String())
	}
}

func (m *Model) revealEditorCaret() {
	if m.EditDoc == nil {
		return
	}
	m.EditCode.Code.Reveal(m.EditDoc.ByteOffset(m.EditDoc.Caret()))
}

func (m *Model) handleEditCodeKey(event gfx.KeyEvent) gfx.EventResult {
	if m.EditDoc == nil || event.Release {
		return gfx.EventResult{}
	}
	primary := event.Modifiers&(gfx.ModifierControl|gfx.ModifierMeta) != 0
	if primary && runtime.GOOS != "darwin" && event.Modifiers&gfx.ModifierShift == 0 && (event.Text == "h" || event.Text == "H") {
		m.openFindBar(true)
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	if cmd, ok := components.FindBarCommandForKey(event, false); ok {
		switch cmd {
		case components.FindBarOpen:
			m.openFindBar(false)
			return gfx.EventResult{Handled: true, Repaint: true}
		case components.FindBarOpenReplace:
			m.openFindBar(true)
			return gfx.EventResult{Handled: true, Repaint: true}
		case components.FindBarNext:
			if m.EditFindOpen {
				m.EditFindSession.Update(m.EditDoc.String())
				if m.EditFindSession.Step(m.EditDoc, true) {
					m.revealEditorCaret()
				}
				return gfx.EventResult{Handled: true, Repaint: true}
			}
		case components.FindBarPrevious:
			if m.EditFindOpen {
				m.EditFindSession.Update(m.EditDoc.String())
				if m.EditFindSession.Step(m.EditDoc, false) {
					m.revealEditorCaret()
				}
				return gfx.EventResult{Handled: true, Repaint: true}
			}
		}
	}
	if cmd, ok := components.CodeEditorCommandForKey(event); ok {
		if cmd.Apply(m.EditDoc) {
			m.revealEditorCaret()
			return gfx.EventResult{Handled: true, Repaint: true}
		}
	}
	if move, ok := components.TextareaMovementForKey(event.Key, event.Modifiers); ok {
		val := m.EditDoc.String()
		byteCaret := m.EditDoc.ByteOffset(m.EditDoc.Caret())
		nextByte := m.EditCode.Code.Move(val, byteCaret, move)
		extend := event.Modifiers&gfx.ModifierShift != 0
		m.EditDoc.MoveTo(m.EditDoc.RuneIndex(nextByte), extend)
		m.revealEditorCaret()
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

func (m *Model) handleEditCodePointer(event gfx.PointerEvent) gfx.EventResult {
	if m.EditDoc == nil {
		return gfx.EventResult{}
	}
	switch event.Kind {
	case gfx.PointerDown:
		if event.Button != gfx.PointerButtonPrimary {
			return gfx.EventResult{}
		}
		if offset, ok := m.EditCode.Code.OffsetAt(gfx.Point{X: event.X, Y: event.Y}); ok {
			extend := event.Modifiers&gfx.ModifierShift != 0
			m.EditDoc.MoveTo(m.EditDoc.RuneIndex(offset), extend)
			m.editFindFocus = gfx.ID{}
			m.editCodeDrag = true
			return gfx.EventResult{Handled: true, Repaint: true}
		}
	case gfx.PointerMove:
		if m.editCodeDrag {
			if offset, ok := m.EditCode.Code.OffsetAt(gfx.Point{X: event.X, Y: event.Y}); ok {
				m.EditDoc.MoveTo(m.EditDoc.RuneIndex(offset), true)
				return gfx.EventResult{Handled: true, Repaint: true}
			}
		}
	case gfx.PointerUp:
		if m.editCodeDrag {
			m.editCodeDrag = false
			return gfx.EventResult{Handled: true}
		}
	}
	return gfx.EventResult{}
}

func (m *Model) handleEditFindKey(event gfx.KeyEvent) gfx.EventResult {
	if event.Release || m.EditDoc == nil {
		return gfx.EventResult{}
	}
	if cmd, ok := components.FindBarCommandForKey(event, true); ok {
		switch cmd {
		case components.FindBarNext:
			m.EditFindSession.Update(m.EditDoc.String())
			if m.EditFindSession.Step(m.EditDoc, true) {
				m.revealEditorCaret()
			}
			return gfx.EventResult{Handled: true, Repaint: true}
		case components.FindBarPrevious:
			m.EditFindSession.Update(m.EditDoc.String())
			if m.EditFindSession.Step(m.EditDoc, false) {
				m.revealEditorCaret()
			}
			return gfx.EventResult{Handled: true, Repaint: true}
		case components.FindBarCloseCommand:
			m.EditFindOpen = false
			m.editFindFocus = gfx.ID{}
			return gfx.EventResult{Handled: true, Repaint: true}
		}
	}
	return gfx.EventResult{}
}

func (m *Model) handleEditFindPointer(event gfx.PointerEvent) gfx.EventResult {
	if event.Kind != gfx.PointerDown || event.Button != gfx.PointerButtonPrimary || m.EditDoc == nil {
		return gfx.EventResult{}
	}
	parts := m.EditFind.Parts()
	switch event.Target {
	case parts.At(codeeditor.PartFind):
		m.editFindFocus = event.Target
		return gfx.EventResult{Handled: true, Repaint: true}
	case parts.At(codeeditor.PartReplacement):
		m.editFindFocus = event.Target
		return gfx.EventResult{Handled: true, Repaint: true}
	case parts.At(codeeditor.PartNext):
		m.EditFindSession.Update(m.EditDoc.String())
		if m.EditFindSession.Step(m.EditDoc, true) {
			m.revealEditorCaret()
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	case parts.At(codeeditor.PartPrevious):
		m.EditFindSession.Update(m.EditDoc.String())
		if m.EditFindSession.Step(m.EditDoc, false) {
			m.revealEditorCaret()
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	case parts.At(codeeditor.PartClose):
		m.EditFindOpen = false
		m.editFindFocus = gfx.ID{}
		return gfx.EventResult{Handled: true, Repaint: true}
	case parts.At(codeeditor.PartMatchCase):
		m.EditFindSession.Options.CaseSensitive = !m.EditFindSession.Options.CaseSensitive
		m.EditFindSession.Update(m.EditDoc.String())
		return gfx.EventResult{Handled: true, Repaint: true}
	case parts.At(codeeditor.PartWholeWord):
		m.EditFindSession.Options.WholeWord = !m.EditFindSession.Options.WholeWord
		m.EditFindSession.Update(m.EditDoc.String())
		return gfx.EventResult{Handled: true, Repaint: true}
	case parts.At(codeeditor.PartRegexp):
		m.EditFindSession.Options.Regexp = !m.EditFindSession.Options.Regexp
		m.EditFindSession.Update(m.EditDoc.String())
		return gfx.EventResult{Handled: true, Repaint: true}
	case parts.At(codeeditor.PartToggleReplace):
		m.EditFind.Snapshot.Replacing = !m.EditFind.Snapshot.Replacing
		return gfx.EventResult{Handled: true, Repaint: true}
	case parts.At(codeeditor.PartReplaceOne):
		m.EditFindSession.Update(m.EditDoc.String())
		m.EditFindSession.ReplaceCurrent(m.EditDoc)
		m.revealEditorCaret()
		return gfx.EventResult{Handled: true, Repaint: true}
	case parts.At(codeeditor.PartReplaceAll):
		m.EditFindSession.Update(m.EditDoc.String())
		if count := m.EditFindSession.ReplaceAll(m.EditDoc); count > 0 {
			m.Toaster.Show("Replaced", fmt.Sprintf("%d occurrences", count), ui.ToastInfo)
		}
		m.revealEditorCaret()
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

func (m *Model) handleEditFindText(ctx window.TextInputContext) *window.TextInput {
	parts := m.EditFind.Parts()
	switch ctx.ID {
	case parts.At(codeeditor.PartFind):
		m.editFindFocus = ctx.ID
		return &window.TextInput{Editor: &m.EditFindSession.Query}
	case parts.At(codeeditor.PartReplacement):
		m.editFindFocus = ctx.ID
		return &window.TextInput{Editor: &m.EditFindSession.Replacement}
	}
	return nil
}

// highlightYAML performs lightweight single-line syntax highlighting for YAML profiles.
func (m *Model) highlightYAML(_ string, line string, dst []components.CodeEditorRun) []components.CodeEditorRun {
	if line == "" {
		return dst
	}
	commentColor := m.Theme.MutedForeground
	keyColor := m.Theme.Primary
	strColor := m.Theme.Success
	numColor := gfx.RGB24(0xF59E0B)

	trimmedLeft := strings.TrimLeft(line, " \t")
	indent := len(line) - len(trimmedLeft)
	if strings.HasPrefix(trimmedLeft, "#") {
		return append(dst, components.CodeEditorRun{Start: indent, End: len(line), Color: commentColor, Italic: true})
	}

	// Find unquoted inline comment.
	codeEnd := len(line)
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle && (i == 0 || line[i-1] != '\\') {
			inDouble = !inDouble
		} else if ch == '#' && !inSingle && !inDouble && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			codeEnd = i
			break
		}
	}

	code := line[:codeEnd]
	searchStart := indent
	if strings.HasPrefix(code[searchStart:], "- ") {
		searchStart += 2
	}
	if colon := strings.IndexByte(code[searchStart:], ':'); colon > 0 {
		colonIdx := searchStart + colon
		if colonIdx+1 == len(code) || code[colonIdx+1] == ' ' || code[colonIdx+1] == '\t' {
			dst = append(dst, components.CodeEditorRun{Start: searchStart, End: colonIdx, Color: keyColor})
			valStart := colonIdx + 1
			for valStart < len(code) && (code[valStart] == ' ' || code[valStart] == '\t') {
				valStart++
			}
			val := strings.TrimRight(code[valStart:], " \t")
			if val != "" {
				valEnd := valStart + len(val)
				if (strings.HasPrefix(val, `"`) && strings.HasSuffix(val, `"`)) ||
					(strings.HasPrefix(val, `'`) && strings.HasSuffix(val, `'`)) {
					dst = append(dst, components.CodeEditorRun{Start: valStart, End: valEnd, Color: strColor})
				} else if val == "true" || val == "false" || val == "null" || val == "~" || isYAMLNumber(val) {
					dst = append(dst, components.CodeEditorRun{Start: valStart, End: valEnd, Color: numColor})
				}
			}
		}
	}
	if codeEnd < len(line) {
		dst = append(dst, components.CodeEditorRun{Start: codeEnd, End: len(line), Color: commentColor, Italic: true})
	}
	return dst
}

func isYAMLNumber(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '-' || s[0] == '+' {
		i++
		if i == len(s) {
			return false
		}
	}
	dots := 0
	for ; i < len(s); i++ {
		if s[i] == '.' {
			dots++
			if dots > 1 {
				return false
			}
			continue
		}
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// OnFileDrop handles dragging .yaml / .yml profile files onto the Shine window.
func (m *Model) OnFileDrop(event gfx.FileDropEvent) gfx.EventResult {
	switch event.Phase {
	case gfx.FileDropOver:
		return gfx.EventResult{Handled: true}
	case gfx.FileDropDrop:
		imported := 0
		var firstErr error
		if len(event.Paths) > 0 {
			for _, p := range event.Paths {
				if !isYAMLFilename(p) {
					continue
				}
				data, err := os.ReadFile(p)
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				name := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
				if _, err := m.App.ImportLocalProfile(name, data); err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				imported++
			}
		} else {
			for _, f := range event.Files {
				if f.IsDir() || !isYAMLFilename(f.Name()) {
					continue
				}
				file := f
				size := int(file.Size())
				if size <= 0 || size > 10<<20 {
					continue
				}
				_ = file.Read(0, size, func(data []byte, err error) {
					if err != nil {
						m.App.PushToast("Import Failed", err.Error(), ui.ToastError)
						return
					}
					name := strings.TrimSuffix(filepath.Base(file.Name()), filepath.Ext(file.Name()))
					m.App.Inv.Post(func() {
						if meta, err := m.App.ImportLocalProfile(name, data); err != nil {
							m.Toaster.Show("Import Failed", err.Error(), ui.ToastError)
						} else {
							m.Page = config.PageProfiles
							m.Toaster.Show("Profile Imported", meta.Name, ui.ToastSuccess)
						}
					})
				})
				imported++
			}
			if imported > 0 {
				return gfx.EventResult{Handled: true, Repaint: true}
			}
		}

		if imported > 0 {
			m.Page = config.PageProfiles
			if imported == 1 {
				m.Toaster.Show("Profile Imported", "Added local YAML profile", ui.ToastSuccess)
			} else {
				m.Toaster.Show("Profiles Imported", fmt.Sprintf("Added %d local YAML profiles", imported), ui.ToastSuccess)
			}
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		if firstErr != nil {
			m.Toaster.Show("Import Failed", firstErr.Error(), ui.ToastError)
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		m.Toaster.Show("Unsupported File", "Drop a .yaml or .yml profile file to import.", ui.ToastWarning)
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

func isYAMLFilename(name string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	return ext == ".yaml" || ext == ".yml"
}
