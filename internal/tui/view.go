package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/malisev/midnight-director/internal/session"
)

const minWidth = 30
const minHeight = 5

func (m Model) View() string {
	if m.width == 0 {
		return ""
	}
	if m.width < minWidth || m.height < minHeight {
		return m.theme.Empty.Render("terminal too small")
	}

	var b strings.Builder
	b.WriteString(m.theme.Title.Render("midnight director"))
	b.WriteString("\n")
	if m.filterQuery != "" {
		b.WriteString(m.renderFilterBanner())
		b.WriteString("\n")
	}

	switch m.mode {
	case modeScreenView, modeScreenInput:
		b.WriteString(m.viewScreen())
	default:
		b.WriteString(m.viewSessionList())
	}

	return b.String()
}

// renderFilterBanner is the prominent, always-visible reminder of what's currently filtered —
// shown right under the title rather than buried in the tips line, so it can't be missed, with
// the clear-filter key spelled out right there instead of relying on it being discoverable
// elsewhere.
func (m Model) renderFilterBanner() string {
	matches := 0
	for _, s := range m.sessions {
		if m.sessionVisible(s) {
			matches++
		}
	}
	text := fmt.Sprintf("🔎 filter: %q — %d of %d sessions  ·  Esc to clear", m.filterQuery, matches, len(m.sessions))
	return m.theme.Title.Render(text)
}

// buildListContent renders the session list and also reports how many extra lines the focused
// session's open popup (menu/mark/emoji/action select, inline input, kill confirm) added below
// its row — ensureFocusedVisible needs that to scroll far enough down that the popup isn't cut
// off by the viewport when the focused row sits near the bottom.
func (m Model) buildListContent() (string, int) {
	if len(m.sessions) == 0 {
		text := "No sessions. Press  n  to create one."
		if m.err != nil {
			// Without this, a failed tmux query looks pixel-for-pixel identical to "there really
			// are zero sessions" — indistinguishable and effectively unreportable (see the
			// "md shows no sessions but tmux list-sessions has them" class of bug).
			text = "Session list failed to load:\n" + m.err.Error() + "\n\n(retrying automatically every 5s)"
		}

		// "n" (new session) and "/" (filter) are reachable regardless of session count — without
		// this, pressing them while the list is empty silently switches mode (the key handler
		// doesn't check len(m.sessions)) but the input box this function used to return early
		// before ever rendering stayed invisible, so every further keystroke — including q/ctrl+c
		// to quit — just typed into an input the user couldn't see, looking exactly like a freeze.
		switch m.mode {
		case modeNewSession:
			return m.theme.Empty.Render(text) + "\n\n" + m.renderInlineInput("  new session: "), 0
		case modeFilter:
			return m.theme.Empty.Render(text) + "\n\n" + m.renderInlineInput("  filter: "), 0
		}

		msg := m.theme.Empty.Render(text)
		return lipgloss.Place(m.viewport.Width, m.viewport.Height, lipgloss.Center, lipgloss.Center, msg), 0
	}

	var b strings.Builder
	extraLines := 0
	shown := 0
	for i, s := range m.sessions {
		if !m.sessionVisible(s) {
			continue
		}
		shown++
		b.WriteString(m.renderSessionRow(i, s))
		b.WriteString("\n")
		if s.Note != "" {
			b.WriteString(m.renderNoteLine(s))
			b.WriteString("\n")
		}
		if i == m.focused {
			var block string
			switch m.mode {
			case modeMenu:
				block = m.viewMenu()
			case modeMarkSelect:
				block = m.viewMarkSelect()
			case modeActionSelect:
				block = m.viewActionSelect()
			case modeEmojiSelect:
				block = m.viewEmojiSelect()
			case modeQuickInput, modeAnnotateInput, modeRenameInput:
				block = m.renderInlineInput("  ")
			case modeKillConfirm:
				block = m.theme.Confirm.Render(fmt.Sprintf(`  Kill "%s"? [y/N]`, s.Name))
			}
			if block != "" {
				b.WriteString(block)
				b.WriteString("\n")
				extraLines = strings.Count(block, "\n") + 1
			}
		}
	}

	if shown == 0 {
		b.WriteString(m.theme.Empty.Render(fmt.Sprintf("  No sessions match %q", m.filterQuery)))
		b.WriteString("\n")
	}

	switch m.mode {
	case modeNewSession:
		b.WriteString(m.renderInlineInput("  new session: "))
		b.WriteString("\n")
	case modeCommandInput:
		b.WriteString(m.renderInlineInput("  command: "))
		b.WriteString("\n")
	case modeFilter:
		b.WriteString(m.renderInlineInput("  filter: "))
		b.WriteString("\n")
	}

	return b.String(), extraLines
}

func (m Model) viewSessionList() string {
	var b strings.Builder
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, m.viewport.View(), m.renderScrollbar()))
	b.WriteString("\n")
	b.WriteString(m.viewCommandBar())
	return b.String()
}

func (m Model) renderScrollbar() string {
	total := m.viewport.TotalLineCount()
	h := m.viewport.Height
	if h <= 0 {
		return ""
	}

	trackStyle := lipgloss.NewStyle().Background(lipgloss.Color("236"))
	thumbStyle := lipgloss.NewStyle().Background(lipgloss.Color("243"))

	track := trackStyle.Render(" ") + " "
	thumb := thumbStyle.Render(" ") + " "

	// no scrollbar needed when all content fits
	if total <= h {
		return strings.Repeat(track+"\n", h-1) + track
	}

	thumbH := h * h / total
	if thumbH < 1 {
		thumbH = 1
	}
	maxTop := h - thumbH
	thumbTop := int(m.viewport.ScrollPercent() * float64(maxTop))

	var b strings.Builder
	for i := 0; i < h; i++ {
		if i >= thumbTop && i < thumbTop+thumbH {
			b.WriteString(thumb)
		} else {
			b.WriteString(track)
		}
		if i < h-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func (m Model) renderSessionRow(i int, s *session.Session) string {
	focused := i == m.focused
	rowWidth := m.width - 2 // subtract scrollbar column

	depth := strings.Count(s.Name, "/")
	treeIndent := strings.Repeat("  ", depth)

	var indicator string
	switch {
	case m.renamedSession == s.Name:
		// flash green for ~1.5s after a rename to show the session moved
		indicator = m.theme.Running.Render("▌")
	case focused:
		indicator = m.theme.SessionNameFocused.Render("▌")
	case depth > 0:
		indicator = m.theme.Hint.Render("└")
	default:
		indicator = " "
	}
	bar := treeIndent + indicator + " "

	// claude icon
	icon := "  "
	if s.IsClaude {
		icon = m.theme.ClaudeIcon.Render("◆ ")
	}

	// name — a mark renders as a colored background pill instead of the
	// normal/focused text style
	var nameStyled string
	if style, ok := markStyle(s.Mark); ok {
		nameStyled = style.Render(s.Name)
	} else if focused {
		nameStyled = m.theme.SessionNameFocused.Render(s.Name)
	} else {
		nameStyled = m.theme.SessionName.Render(s.Name)
	}

	namePrefix := bar + icon + nameStyled
	if s.Emoji != "" {
		namePrefix += " " + s.Emoji
	}
	if pad := m.nameColumnWidth() - lipgloss.Width(namePrefix); pad > 0 {
		namePrefix += strings.Repeat(" ", pad)
	}

	// status badge
	var badge string
	switch s.State {
	case session.StateIdle:
		badge = m.theme.Idle.Render("idle")
	case session.StateRunning:
		badge = m.theme.Running.Render(m.spinner.View() + " running")
	case session.StateDone:
		badge = m.theme.Done.Render("✓ done")
	case session.StateWaiting:
		badge = m.theme.Waiting.Render("waiting")
	}
	if pad := m.badgeColumnWidth() - lipgloss.Width(badge); pad > 0 {
		badge += strings.Repeat(" ", pad)
	}

	fixed := lipgloss.Width(namePrefix) + 2 + lipgloss.Width(badge) + 2
	detailAvail := rowWidth - fixed
	if detailAvail < 0 {
		detailAvail = 0
	}
	detail := m.renderDetail(s, detailAvail)

	row := namePrefix + "  " + badge + "  " + detail
	if focused {
		row = m.theme.Focused.Width(rowWidth).Render(row)
	}
	return row
}

func (m Model) nameColumnWidth() int {
	maxW := (m.width - 2) / 2
	if maxW < 10 {
		maxW = 10
	}
	w := 0
	for _, s := range m.sessions {
		if !m.sessionVisible(s) {
			continue
		}
		depth := strings.Count(s.Name, "/")
		prefix := 2*depth + 2 + 2 + lipgloss.Width(s.Name) // bar + icon + name
		if s.Emoji != "" {
			prefix += 1 + lipgloss.Width(s.Emoji) // " " + emoji
		}
		if prefix > w {
			w = prefix
		}
	}
	if w > maxW {
		w = maxW
	}
	return w
}

func (m Model) badgeColumnWidth() int {
	w := lipgloss.Width("idle")
	if x := lipgloss.Width(m.spinner.View() + " running"); x > w {
		w = x
	}
	if x := lipgloss.Width("✓ done"); x > w {
		w = x
	}
	if x := lipgloss.Width("waiting"); x > w {
		w = x
	}
	return w
}

func (m Model) renderNoteLine(s *session.Session) string {
	depth := strings.Count(s.Name, "/")
	indent := strings.Repeat("  ", depth) + "          "
	available := m.width - 2 - len([]rune(indent)) - len("note: ")
	note := []rune(s.Note)
	if len(note) > available && available > 1 {
		note = append(note[:available-1], '…')
	}
	return m.theme.Note.Render(indent + "note: " + string(note))
}

func (m Model) renderDetail(s *session.Session, available int) string {
	if available < 4 {
		return ""
	}

	var text string
	var style lipgloss.Style

	switch {
	case s.IsSummarizing:
		text = "⟳ summarizing…"
		style = m.theme.Hint
	case s.Summary != "":
		text = "✦ " + s.Summary
		style = m.theme.Summary
	case s.Title != "":
		text = s.Title
		style = m.theme.Hint
	case s.State == session.StateRunning && s.StreamChunk != "":
		text = s.StreamChunk
		style = m.theme.StreamChunk
	case s.Hint != "":
		text = s.Hint
		style = m.theme.Hint
	default:
		return ""
	}

	runes := []rune(text)
	if len(runes) > available {
		runes = runes[:available-1]
		text = string(runes) + "…"
	}
	return style.Render(text)
}

func (m Model) renderInlineInput(prefix string) string {
	return m.theme.InputPrompt.Render(prefix + m.input.View())
}

func (m Model) viewMenu() string {
	var rows []string
	for i, item := range m.menuEntries() {
		if i == m.menuCursor {
			rows = append(rows, m.theme.MenuSelected.Render(item.label))
		} else {
			rows = append(rows, m.theme.MenuNormal.Render(item.label))
		}
	}
	return lipgloss.NewStyle().MarginLeft(2).Render(m.theme.Menu.Render(strings.Join(rows, "\n")))
}

func (m Model) viewMarkSelect() string {
	var rows []string
	for i, opt := range markOptions {
		style, _ := markStyle(opt.key)
		pill := style.Render(opt.label)
		if i == m.markCursor {
			rows = append(rows, m.theme.MenuSelected.Render(pill))
		} else {
			rows = append(rows, m.theme.MenuNormal.Render(pill))
		}
	}
	return lipgloss.NewStyle().MarginLeft(2).Render(m.theme.Menu.Render(strings.Join(rows, "\n")))
}

func (m Model) viewActionSelect() string {
	var rows []string
	for i, opt := range m.actionOptions {
		if i == m.actionCursor {
			rows = append(rows, m.theme.MenuSelected.Render(opt.Name))
		} else {
			rows = append(rows, m.theme.MenuNormal.Render(opt.Name))
		}
	}
	return lipgloss.NewStyle().MarginLeft(2).Render(m.theme.Menu.Render(strings.Join(rows, "\n")))
}

func (m Model) viewEmojiSelect() string {
	var rows []string
	for i, opt := range emojiOptions {
		line := opt.emoji + " " + opt.label
		if i == m.emojiCursor {
			rows = append(rows, m.theme.MenuSelected.Render(line))
		} else {
			rows = append(rows, m.theme.MenuNormal.Render(line))
		}
	}
	return lipgloss.NewStyle().MarginLeft(2).Render(m.theme.Menu.Render(strings.Join(rows, "\n")))
}

func (m Model) viewScreen() string {
	var b strings.Builder

	borderColor := m.theme.Shortcut.GetForeground()
	hasTitle := len(m.sessions) > 0
	screenBox := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderTop(!hasTitle).
		BorderLeft(false).
		BorderRight(false).
		BorderForeground(borderColor).
		Width(m.width).
		Render(m.screenViewport.View())

	if hasTitle {
		b.WriteString(m.renderScreenTitleBar(m.sessions[m.focused].Name, m.width, borderColor))
		b.WriteString("\n")
	}
	b.WriteString(screenBox)
	b.WriteString("\n")

	if m.mode == modeScreenInput {
		b.WriteString(m.screenInput.View())
		b.WriteString("\n")
		b.WriteString(m.theme.Shortcut.Render("  [enter] send   [ctrl+j/alt+enter] newline   [esc] cancel"))
	} else {
		hint := "  [i] send  [p] prompt  [c] connect  [↑/↓] scroll  [G] bottom  [esc] close"
		if !m.screenViewport.AtBottom() {
			hint += "  " + m.theme.Hint.Render("(scrolled — press G to resume live)")
		}
		b.WriteString(m.theme.Shortcut.Render(hint))
	}
	b.WriteString("\n")

	return b.String()
}

// renderScreenTitleBar draws a plain top border line with the session name embedded, e.g.
// "── weather ──────"; no corner glyphs since the box below has no left/right border to
// connect them to. borderWidth must match the box's own Width(...) so the lines line up.
func (m Model) renderScreenTitleBar(name string, borderWidth int, borderColor lipgloss.TerminalColor) string {
	border := lipgloss.RoundedBorder()
	borderStyle := lipgloss.NewStyle().Foreground(borderColor)

	const leftGap = 1
	label := " " + name + " "
	if lipgloss.Width(label) > borderWidth-leftGap {
		inner := max(borderWidth-leftGap-2, 1) // minus the two surrounding spaces
		label = " " + ansi.Truncate(name, inner, "…") + " "
	}
	rightGap := max(borderWidth-leftGap-lipgloss.Width(label), 0)

	return borderStyle.Render(strings.Repeat(border.Top, leftGap)) +
		m.theme.SessionNameFocused.Render(label) +
		borderStyle.Render(strings.Repeat(border.Top, rightGap))
}

func (m Model) viewCommandBar() string {
	h := m.help
	h.Width = m.width - 6
	h.ShowAll = true

	tipsText := m.actionFlash
	if tipsText == "" {
		promptsPath := "~/.config/midnight-director/{prompts.json,prompts/*.{txt,md}}"
		tipsText = "prompts: " + promptsPath + "  ·  placeholders: {{variable}} {{from:parent}} {{from:name:10l}}  ·  o=child session"
	}

	// Truncate to one line so the bar height stays predictable on narrow terminals.
	// CommandBar is Width(m.width-2) with Padding(0,1), so inner width = m.width-4.
	if innerW := m.width - 4; innerW > 0 {
		if runes := []rune(tipsText); len(runes) > innerW {
			tipsText = string(runes[:innerW-1]) + "…"
		}
	}

	tips := m.theme.Hint.Render(tipsText)
	return m.theme.CommandBar.Width(m.width - 2).Render(h.View(m.helpKeys()) + "\n" + tips)
}
