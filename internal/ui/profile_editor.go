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
		LineNumbers:           true,
		CurrentLine:           true,
		MatchBrackets:         true,
		ShowCaret:             true,
		TabWidth:              2,
		Language:              "yaml",
		Highlight:             m.highlightYAML,
		ScrollbarID:           codeeditor.Shown,
		HorizontalScrollbarID: codeeditor.Shown,
	}
	m.EditCode.Key = m.handleEditCodeKey
	m.EditCode.Pointer = m.handleEditCodePointer
	m.EditCode.Text = m.handleEditCodeText

	// Declare the code editor with an outer RoleGroup container so Viva's
	// TextInputHit skips the outer slot hit (which defaults to single-line
	// opaque text) and binds directly to CodeEditor.Paint's multiline,
	// transparent, self-placed RoleTextField hit.
	m.editCodeHandlers = ui.Handlers{
		Role:    gfx.RoleGroup,
		Cursor:  gfx.PointerCursorText,
		Key:     m.handleEditCodeKey,
		Pointer: m.handleEditCodeControlPointer,
		Scroll:  m.handleEditCodeScroll,
		Text:    m.handleEditCodeText,
	}

	m.EditFind.Snapshot = components.FindBarSnapshot{
		Find: components.InputSnapshot{
			ID: codeeditor.Shown,
		},
		Replacement: components.InputSnapshot{
			ID: codeeditor.Shown,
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
	}
	m.applyFindBarLanguage()
	m.EditFind.Key = m.handleEditFindKey
	m.EditFind.Pointer = m.handleEditFindPointer
	m.EditFind.Text = m.handleEditFindText
}

// applyFindBarLanguage writes the find bar's hints and accessible names in the current
// display language, so a language switch shows without reopening the editor.
func (m *Model) applyFindBarLanguage() {
	snap := &m.EditFind.Snapshot
	snap.Find.Label = m.T("在 YAML 中查找", "Find in YAML")
	snap.Find.Placeholder = m.T("查找...", "Find...")
	snap.Replacement.Label = m.T("在 YAML 中替换", "Replace in YAML")
	snap.Replacement.Placeholder = m.T("替换为...", "Replace with...")
	snap.Labels = components.FindBarLabels{
		Previous:      m.T("上一个匹配", "Previous Match"),
		Next:          m.T("下一个匹配", "Next Match"),
		Close:         m.T("关闭查找栏", "Close Find Bar"),
		MatchCase:     m.T("区分大小写", "Match Case"),
		WholeWord:     m.T("全词匹配", "Whole Word"),
		Regexp:        m.T("正则表达式", "Regular Expression"),
		ToggleReplace: m.T("切换替换", "Toggle Replace"),
		ReplaceOne:    m.T("替换", "Replace"),
		ReplaceAll:    m.T("全部替换", "Replace All"),
	}
	snap.ReplaceOneText = m.T("替换", "Replace")
	snap.ReplaceAllText = m.T("全部", "All")
}

func (m *Model) openProfileEditor(id, name, content string) {
	m.openYAMLModal("profile", id, name, content)
}

func (m *Model) openYAMLModal(kind, id, name, content string) {
	if kind == "" {
		kind = "profile"
	}
	m.EditTargetKind = kind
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
	value := m.EditDoc.String()
	m.EditYAML = value
	m.EditCode.Document = m.EditDoc
	m.EditCode.Snapshot.LineNumbers = true
	m.EditCode.Snapshot.CurrentLine = true
	m.EditCode.Snapshot.MatchBrackets = true
	m.EditCode.Snapshot.ShowCaret = true
	m.EditCode.Snapshot.TabWidth = 2
	m.EditCode.Snapshot.Language = "yaml"
	m.EditCode.Snapshot.Highlight = m.highlightYAML
	m.EditCode.Snapshot.ScrollbarID = codeeditor.Shown
	m.EditCode.Snapshot.HorizontalScrollbarID = codeeditor.Shown

	m.applyFindBarLanguage()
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
			snap.Status = m.T("无效正则", "Invalid expression")
			snap.NoResults = true
			snap.Disabled = true
		case total == 0:
			snap.Status = m.T("无匹配项", "No results")
			snap.NoResults = true
			snap.Disabled = true
		default:
			suffix := ""
			if m.EditFindSession.Truncated() {
				suffix = "+"
			}
			snap.Status = fmt.Sprintf(m.T("第 %d / %d 项%s", "%d of %d%s"), cur, total, suffix)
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

func (m *Model) revealEditorCaret() {
	m.EditCode.Code.Reveal(m.EditDoc.ByteOffset(m.EditDoc.Caret()))
}

func (m *Model) paintEditCodeControl() ui.Box {
	return ui.Control(m.T("配置 YAML", "Profile YAML"), &m.editCodeHandlers).Draw(m.drawEditCode)
}

func (m *Model) drawEditCode(d *ui.DrawContext) {
	snapshot := m.EditCode.Snapshot
	if m.EditDoc != nil {
		snapshot.Value = m.EditDoc.String()
		snapshot.Caret = m.EditDoc.ByteOffset(m.EditDoc.Caret())
		selection := m.EditDoc.Selection()
		snapshot.SelectionStart = m.EditDoc.ByteOffset(selection.Start)
		snapshot.SelectionEnd = m.EditDoc.ByteOffset(selection.End)
		snapshot.CompositionStart, snapshot.CompositionEnd = 0, 0
		if composition, ok := m.EditDoc.Composition(); ok {
			snapshot.CompositionStart = m.EditDoc.ByteOffset(composition.Start)
			snapshot.CompositionEnd = m.EditDoc.ByteOffset(composition.End)
		}
	}
	snapshot.ID = d.Node.ID
	snapshot.Label = d.Label
	snapshot.Focused = d.Canvas.Focused() == d.Node.ID
	snapshot.ShowCaret = true
	parts := m.editCodeHandlers.Parts()
	if !snapshot.ScrollbarID.IsZero() {
		snapshot.ScrollbarID = parts.At(0)
	}
	if !snapshot.HorizontalScrollbarID.IsZero() {
		snapshot.HorizontalScrollbarID = parts.At(1)
	}
	m.EditCode.Code.Paint(d.Canvas, *d.Theme, d.Rect, snapshot)
}

func (m *Model) handleEditCodeControlPointer(event gfx.PointerEvent) gfx.EventResult {
	if result := m.EditCode.Code.Pointer(event); result.Handled {
		return result
	}
	return m.handleEditCodePointer(event)
}

func (m *Model) handleEditCodeScroll(event gfx.ScrollEvent) gfx.EventResult {
	return m.EditCode.Code.Scroll(event)
}

func (m *Model) handleEditCodeText(_ window.TextInputContext) *window.TextInput {
	return &window.TextInput{
		Editor:             m.EditDoc,
		HideNativeOverlays: true,
	}
}

func (m *Model) handleEditCodeKey(event gfx.KeyEvent) gfx.EventResult {
	if event.Release {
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
	switch event.Kind {
	case gfx.PointerDown:
		if event.Button != gfx.PointerButtonPrimary {
			return gfx.EventResult{}
		}
		if offset, ok := m.EditCode.Code.OffsetAt(gfx.Point{X: event.X, Y: event.Y}); ok {
			m.editFindFocus = gfx.ID{}
			runeIdx := m.EditDoc.RuneIndex(offset)
			if event.ClickCount >= 3 {
				start, end := lineRuneRange(m.EditDoc.String(), runeIdx)
				m.EditDoc.SetSelection(text.Range{Start: start, End: end})
				m.editCodeDrag = false
				return gfx.EventResult{Handled: true, Repaint: true}
			}
			if event.ClickCount == 2 {
				m.EditDoc.SetSelection(text.WordRange(m.EditDoc.String(), runeIdx))
				m.editCodeDrag = false
				return gfx.EventResult{Handled: true, Repaint: true}
			}
			extend := event.Modifiers&gfx.ModifierShift != 0
			m.EditDoc.MoveTo(runeIdx, extend)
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

func lineRuneRange(value string, runeIdx int) (int, int) {
	runes := []rune(value)
	if runeIdx < 0 {
		runeIdx = 0
	}
	if runeIdx > len(runes) {
		runeIdx = len(runes)
	}
	start := runeIdx
	for start > 0 && runes[start-1] != '\n' {
		start--
	}
	end := runeIdx
	for end < len(runes) && runes[end] != '\n' {
		end++
	}
	return start, end
}

func (m *Model) handleEditFindKey(event gfx.KeyEvent) gfx.EventResult {
	if event.Release {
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
	if event.Kind != gfx.PointerDown || event.Button != gfx.PointerButtonPrimary {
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
			m.Toaster.Show(m.T("已替换", "Replaced"), fmt.Sprintf(m.T("共替换 %d 处", "%d occurrences replaced"), count), ui.ToastInfo)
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
		dropAsOverride := m.Page == config.PageOverrides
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
				var importErr error
				if dropAsOverride {
					_, importErr = m.App.ImportLocalOverride(name, data, false)
				} else {
					_, importErr = m.App.ImportLocalProfile(name, data)
				}
				if importErr != nil {
					if firstErr == nil {
						firstErr = importErr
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
						m.App.PushToast(m.T("导入失败", "Import failed"), err.Error(), ui.ToastError)
						return
					}
					name := strings.TrimSuffix(filepath.Base(file.Name()), filepath.Ext(file.Name()))
					m.postImport(func() {
						if dropAsOverride {
							if meta, err := m.App.ImportLocalOverride(name, data, false); err != nil {
								m.Toaster.Show(m.T("导入覆写失败", "Override import failed"), err.Error(), ui.ToastError)
							} else {
								m.Page = config.PageOverrides
								m.Toaster.Show(m.T("已导入覆写", "Override Imported"), meta.Name, ui.ToastSuccess)
							}
							return
						}
						if meta, err := m.App.ImportLocalProfile(name, data); err != nil {
							m.Toaster.Show(m.T("导入失败", "Import failed"), err.Error(), ui.ToastError)
						} else {
							m.Page = config.PageProfiles
							m.Toaster.Show(m.T("已导入订阅", "Profile Imported"), meta.Name, ui.ToastSuccess)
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
			if dropAsOverride {
				m.Page = config.PageOverrides
				if imported == 1 {
					m.Toaster.Show(m.T("已导入覆写", "Override Imported"), m.T("已添加本地 YAML 覆写", "Added a local YAML override"), ui.ToastSuccess)
				} else {
					m.Toaster.Show(m.T("已导入覆写", "Overrides Imported"), fmt.Sprintf(m.T("已添加 %d 个本地 YAML 覆写", "Added %d local YAML overrides"), imported), ui.ToastSuccess)
				}
				return gfx.EventResult{Handled: true, Repaint: true}
			}
			m.Page = config.PageProfiles
			if imported == 1 {
				m.Toaster.Show(m.T("已导入订阅", "Profile Imported"), m.T("已添加本地 YAML 配置", "Added a local YAML profile"), ui.ToastSuccess)
			} else {
				m.Toaster.Show(m.T("已导入订阅", "Profiles Imported"), fmt.Sprintf(m.T("已添加 %d 个本地 YAML 配置", "Added %d local YAML profiles"), imported), ui.ToastSuccess)
			}
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		if firstErr != nil {
			m.Toaster.Show(m.T("导入失败", "Import failed"), firstErr.Error(), ui.ToastError)
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		m.Toaster.Show(m.T("不支持的文件类型", "Unsupported file type"), m.T("请拖入 .yaml 或 .yml 配置文件进行导入。", "Drop a .yaml or .yml configuration file to import it."), ui.ToastWarning)
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

func isYAMLFilename(name string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	return ext == ".yaml" || ext == ".yml"
}
