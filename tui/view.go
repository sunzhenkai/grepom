package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/wii/grepom/cicd"
)

// View renders the full responsive Bubble Tea screen.
func (m Model) View() string {
	if m.quitting {
		return ""
	}

	w := m.width
	h := m.height
	if w < 20 {
		w = 80
	}
	if h < 8 {
		h = 24
	}

	// Render modal overlay on top if active (clean full-frame centered modal).
	if m.modal != ModalNone {
		return m.renderWithModal(w, h)
	}

	header := m.renderHeader(w)
	footer := m.renderFooter(w)

	headerH := lipgloss.Height(header)
	footerH := lipgloss.Height(footer)
	bodyH := h - headerH - footerH
	if bodyH < 3 {
		bodyH = 3
	}

	var body string
	switch m.tab {
	case TabRepos:
		body = m.renderReposView(w, bodyH)
	case TabGroups:
		body = m.renderGroupsView(w, bodyH)
	case TabServices:
		body = m.renderServicesView(w, bodyH)
	case TabActivity:
		body = m.renderActivityView(w, bodyH)
	}

	body = fitHeight(body, bodyH)
	return header + "\n" + body + "\n" + footer
}

func (m Model) modalBodyHeight() int {
	h := m.height - 10
	if h < 5 {
		h = 5
	}
	return h
}

func (m Model) renderHeader(w int) string {
	// Line 1: brand + tabs + workspace badge
	var tabs []string
	running := m.runningActivitiesCount()
	for i := TabRepos; i <= TabActivity; i++ {
		label := fmt.Sprintf("%d:%s", int(i)+1, i.Title())
		if i == TabActivity && running > 0 {
			label = fmt.Sprintf("%d:%s(%d)", int(i)+1, i.Title(), running)
		}
		if i == m.tab {
			tabs = append(tabs, styleTabActive.Render(label))
		} else {
			tabs = append(tabs, styleTabInactive.Render(label))
		}
	}
	left := styleBrand.Render("grepom") + " " + strings.Join(tabs, " ")

	right := ""
	if m.loadingWorkspace {
		right = styleMuted.Render("loading...")
	} else if m.snap != nil {
		if m.snap.Standalone {
			right = styleWarning.Render("standalone")
		} else if m.snap.ConfigPath != "" {
			right = styleMuted.Render(filepath.Base(filepath.Dir(m.snap.ConfigPath)) + "/" + filepath.Base(m.snap.ConfigPath))
		}
	}

	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(right)
	var line1 string
	if leftW+rightW+2 <= w {
		line1 = left + strings.Repeat(" ", w-leftW-rightW) + right
	} else {
		line1 = truncateDisplay(left, w)
	}

	// Line 2: contextual status strip or live running job progress bar
	var line2 string
	if active := m.latestRunningActivity(); active != nil {
		bar := renderProgressBar(active.Done, active.Total, 14)
		cur := ""
		if active.Current != "" {
			cur = " · " + active.Current
		}
		info := fmt.Sprintf("Running: %s %s %d/%d%s  (Ctrl+X cancel)", active.Title, bar, active.Done, active.Total, cur)
		line2 = styleAccent.Render(truncateDisplay(info, w))
	} else if m.tab == TabRepos {
		counts := m.repoCounts()
		var parts []string
		parts = append(parts, "Scope:"+m.activeScope().Label())
		parts = append(parts, "Filter:"+m.statusFilter.Label())
		parts = append(parts, fmt.Sprintf("Total:%d", counts.Total))
		if counts.Dirty > 0 {
			parts = append(parts, styleWarning.Render(fmt.Sprintf("Dirty:%d", counts.Dirty)))
		}
		if counts.Ahead > 0 {
			parts = append(parts, styleAccent.Render(fmt.Sprintf("Ahead:%d", counts.Ahead)))
		}
		if counts.Behind > 0 {
			parts = append(parts, stylePrimary.Render(fmt.Sprintf("Behind:%d", counts.Behind)))
		}
		if counts.NotCloned > 0 {
			parts = append(parts, styleMuted.Render(fmt.Sprintf("Missing:%d", counts.NotCloned)))
		}
		if len(m.selected) > 0 {
			parts = append(parts, styleSuccess.Render(fmt.Sprintf("Sel:%d", len(m.selected))))
		}
		if m.refreshing {
			parts = append(parts, styleMuted.Render(fmt.Sprintf("checking %d/%d...", m.refreshDone, m.refreshTotal)))
		}
		line2 = truncateDisplay(strings.Join(parts, "  "), w)
	} else if m.tab == TabGroups {
		n := 0
		if m.snap != nil {
			n = len(m.snap.Groups)
		}
		line2 = styleMuted.Render(truncateDisplay(fmt.Sprintf("Virtual groups, groups, and resources (%d items) — Enter to filter Repos", n), w))
	} else if m.tab == TabServices {
		n := 0
		if m.snap != nil {
			n = len(m.snap.Services)
		}
		line2 = styleMuted.Render(truncateDisplay(fmt.Sprintf("Local services (%d) — configured in .grepom.yml + active registry", n), w))
	} else {
		line2 = styleMuted.Render(truncateDisplay(fmt.Sprintf("Background tasks & operation logs (%d entries)", len(m.activities)), w))
	}

	sep := styleMuted.Render(strings.Repeat("─", w))
	return line1 + "\n" + line2 + "\n" + sep
}

func (m Model) renderFooter(w int) string {
	sep := styleMuted.Render(strings.Repeat("─", w))

	var toastLine string
	if m.toast.Text != "" {
		txt := truncateDisplay(m.toast.Text, w)
		switch m.toast.Kind {
		case toastError:
			toastLine = styleDanger.Render("✗ " + txt)
		case toastSuccess:
			toastLine = styleSuccess.Render("✓ " + txt)
		case toastWarn:
			toastLine = styleWarning.Render("! " + txt)
		default:
			toastLine = stylePrimary.Render("• " + txt)
		}
	} else {
		toastLine = styleMuted.Render("Tip: press : for all commands with CLI hints, ? for full shortcut help")
	}

	var pairs [][2]string
	if m.searching {
		pairs = [][2]string{{"Enter", "apply"}, {"Esc", "clear search"}}
	} else {
		switch m.tab {
		case TabRepos:
			pairs = [][2]string{
				{"/", "search"},
				{"g", "scope"},
				{"f", "filter"},
				{"Space", "select"},
				{"p", "pull"},
				{"c", "clone"},
				{"s", "sync"},
				{"S", "scan"},
				{"u", "push"},
				{"m", "mr"},
				{"w", "ci"},
				{"t", "tag"},
				{":", "cmds"},
				{"?", "help"},
				{"q", "quit"},
			}
		case TabGroups:
			pairs = [][2]string{
				{"Enter", "filter repos"},
				{"s", "sync"},
				{"c", "clone"},
				{"p", "pull"},
				{"S", "scan"},
				{"r", "reload"},
				{":", "cmds"},
				{"?", "help"},
				{"q", "quit"},
			}
		case TabServices:
			pairs = [][2]string{
				{"u/Enter", "start"},
				{"s", "stop"},
				{"S", "kill-9"},
				{"R", "restart"},
				{"l", "logs"},
				{"d", "detail"},
				{"c", "clean"},
				{"r", "refresh"},
				{":", "cmds"},
				{"q", "quit"},
			}
		case TabActivity:
			pairs = [][2]string{
				{"Enter", "view log"},
				{"Ctrl+X", "cancel"},
				{"C", "clear done"},
				{":", "cmds"},
				{"?", "help"},
				{"q", "quit"},
			}
		}
	}

	hintLine := formatKeyHints(pairs, w)
	return sep + "\n" + toastLine + "\n" + hintLine
}

func (m Model) renderReposView(w, h int) string {
	if m.loadingWorkspace {
		return "Loading workspace..."
	}
	if m.loadErr != "" {
		return styleDanger.Render("Error loading workspace:\n" + m.loadErr + "\n\nPress i to init a new .grepom.yml or q to quit.")
	}
	if m.snap != nil && m.snap.Standalone && !m.snap.StandaloneGit {
		return m.renderStandaloneQuickStart(w, h)
	}

	// Wide split-pane vs narrow single-column layout.
	if w >= 100 {
		leftW := (w * 62) / 100
		if leftW < 54 {
			leftW = 54
		}
		rightW := w - leftW - 1
		if rightW < 26 {
			rightW = 26
		}
		left := m.renderRepoTable(leftW, h)
		right := m.renderRepoDetailPane(rightW, h)
		return lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
	}

	if m.showDetail && h >= 10 {
		detailH := 7
		listH := h - detailH - 1
		if listH < 3 {
			listH = 3
		}
		return m.renderRepoTable(w, listH) + "\n" + m.renderRepoDetailPane(w, detailH)
	}
	return m.renderRepoTable(w, h)
}

func (m Model) renderStandaloneQuickStart(w, _ int) string {
	lines := []string{
		styleBold.Render("No .grepom.yml found in this directory or parent directories"),
		"",
		fmt.Sprintf("Working directory: %s", m.snap.Cwd),
		"",
		"Quick actions:",
		"  i      Initialize a new .grepom.yml configuration file",
		"  :      Open Command Palette (search all grepom actions & CLI hints)",
		"  3      Switch to Services tab to inspect local background processes",
		"  ?      Show all keyboard shortcuts",
	}
	content := strings.Join(lines, "\n")
	boxW := minInt(w-2, 76)
	if boxW < 24 {
		return content
	}
	return stylePanel.Width(boxW).Render(content)
}

func (m Model) renderRepoTable(w, h int) string {
	var lines []string

	// Search line
	searchPrefix := "/ "
	if m.searching {
		searchPrefix = stylePrimary.Render("/ ")
	} else {
		searchPrefix = styleMuted.Render("/ ")
	}
	searchBar := searchPrefix + m.searchInput.Render(m.searching, maxInt(10, w-4))
	lines = append(lines, searchBar)

	visible := m.visibleRepos()
	if len(visible) == 0 {
		lines = append(lines, "", styleMuted.Render("No repositories match the current scope/filter/search."))
		return strings.Join(lines, "\n")
	}

	// Column layout adapts to terminal width.
	compact := w < 60
	var headerLine string
	nameW, groupW, branchW, statusW := 22, 12, 12, 12
	if compact {
		statusW = 11
		nameW = maxInt(10, w-statusW-6)
		headerLine = fmt.Sprintf("  %s %s", padRight("REPO", nameW), padRight("STATUS", statusW))
	} else {
		statusW = 12
		branchW = 13
		groupW = 13
		nameW = maxInt(14, w-groupW-branchW-statusW-10)
		headerLine = fmt.Sprintf("      %s %s %s %s",
			padRight("REPO", nameW),
			padRight("GROUP", groupW),
			padRight("BRANCH", branchW),
			padRight("STATUS", statusW),
		)
	}
	lines = append(lines, styleBold.Render(truncateDisplay(headerLine, w)))

	listRows := h - 2
	if listRows < 1 {
		listRows = 1
	}

	start := m.repoOffset
	if m.repoCursor < start {
		start = m.repoCursor
	}
	if m.repoCursor >= start+listRows {
		start = m.repoCursor - listRows + 1
	}
	if start < 0 {
		start = 0
	}
	end := minInt(len(visible), start+listRows)

	for i := start; i < end; i++ {
		item := visible[i]
		cursorMark := " "
		if i == m.repoCursor {
			cursorMark = ">"
		}
		checkMark := "[ ]"
		if m.selected[item.FullPath] {
			checkMark = "[x]"
		}
		statusLabel, styledStatus := formatRepoStatusBadge(item)
		branch := "-"
		if item.StatusReady && item.Status != nil && item.Status.Branch != "" {
			branch = item.Status.Branch
		}

		var row string
		if compact {
			if i == m.repoCursor {
				row = styleSelectedRow.Render(padRight(fmt.Sprintf("%s %s %s", cursorMark, padRight(item.Repo.Name, nameW), padRight(statusLabel, statusW)), w))
			} else {
				row = fmt.Sprintf("%s %s %s", cursorMark, padRight(item.Repo.Name, nameW), styledStatus)
			}
		} else {
			grp := emptyDash(item.Repo.GroupName)
			if i == m.repoCursor {
				plain := fmt.Sprintf("%s %s %s %s %s %s",
					cursorMark,
					checkMark,
					padRight(item.Repo.Name, nameW),
					padRight(grp, groupW),
					padRight(branch, branchW),
					padRight(statusLabel, statusW),
				)
				row = styleSelectedRow.Render(padRight(plain, w))
			} else {
				row = fmt.Sprintf("%s %s %s %s %s %s",
					cursorMark,
					checkMark,
					padRight(item.Repo.Name, nameW),
					styleMuted.Render(padRight(grp, groupW)),
					padRight(branch, branchW),
					styledStatus,
				)
			}
		}
		lines = append(lines, row)
	}

	return strings.Join(lines, "\n")
}

func formatRepoStatusBadge(item RepoItem) (plain string, styled string) {
	if !item.StatusReady || item.Status == nil {
		return "...", styleMuted.Render("...")
	}
	st := item.Status
	switch {
	case !st.Cloned || st.NotARepo:
		return "not cloned", styleMuted.Render("not cloned")
	case !st.Clean:
		p := fmt.Sprintf("dirty(%d)", st.Dirty)
		return p, styleWarning.Render(p)
	case st.Ahead > 0:
		p := fmt.Sprintf("ahead %d", st.Ahead)
		return p, styleAccent.Render(p)
	case st.Behind > 0:
		p := fmt.Sprintf("behind %d", st.Behind)
		return p, stylePrimary.Render(p)
	default:
		return "clean", styleSuccess.Render("clean")
	}
}

func (m Model) renderRepoDetailPane(w, h int) string {
	innerW := maxInt(16, w-4)
	cur := m.currentRepo()
	if cur == nil {
		return stylePanel.Width(maxInt(18, w-2)).Height(maxInt(3, h-2)).Render(styleMuted.Render("No repository selected."))
	}
	statusPlain, statusStyled := formatRepoStatusBadge(*cur)
	_ = statusPlain

	branch := "-"
	ab := "-"
	if cur.StatusReady && cur.Status != nil {
		if cur.Status.Branch != "" {
			branch = cur.Status.Branch
		}
		if cur.Status.Cloned && !cur.Status.NotARepo {
			ab = fmt.Sprintf("dirty:%d  ahead:%d  behind:%d", cur.Status.Dirty, cur.Status.Ahead, cur.Status.Behind)
		}
	}
	remote := cur.Repo.SSHURL
	if remote == "" {
		remote = cur.Repo.CloneURL
	}
	lines := []string{
		styleBold.Render(truncateDisplay(cur.Repo.Name, innerW)),
		"",
		fmt.Sprintf("%s %s", styleMuted.Render("Status:  "), statusStyled),
		fmt.Sprintf("%s %s", styleMuted.Render("Branch:  "), truncateDisplay(branch, innerW-10)),
		fmt.Sprintf("%s %s", styleMuted.Render("Delta:   "), truncateDisplay(ab, innerW-10)),
		fmt.Sprintf("%s %s", styleMuted.Render("Group:   "), truncateDisplay(emptyDash(cur.Repo.GroupName), innerW-10)),
		fmt.Sprintf("%s %s", styleMuted.Render("Resource:"), truncateDisplay(emptyDash(cur.Repo.Resource), innerW-10)),
		fmt.Sprintf("%s %s", styleMuted.Render("Path:    "), truncateDisplay(cur.FullPath, innerW-10)),
		fmt.Sprintf("%s %s", styleMuted.Render("Remote:  "), truncateDisplay(emptyDash(remote), innerW-10)),
		"",
		styleMuted.Render(truncateDisplay("Actions: p pull · c clone · S scan · u push · m mr · w ci · t tag", innerW)),
	}
	if m.opts.PrintDir {
		lines = append(lines, stylePrimary.Render(truncateDisplay("Press G to exit & cd into this repository", innerW)))
	}
	content := strings.Join(lines, "\n")
	return stylePanel.Width(maxInt(18, w-2)).Height(maxInt(3, h-2)).Render(content)
}

func (m Model) renderGroupsView(w, h int) string {
	if m.snap == nil || len(m.snap.Groups) == 0 {
		return styleMuted.Render("No virtual groups, groups, or resources configured.\nPress : and choose 'Add resource' or 'Add group'.")
	}

	kindW := 10
	nameW := 18
	reposW := 12
	infoW := maxInt(12, w-kindW-nameW-reposW-8)

	var lines []string
	lines = append(lines, styleBold.Render(truncateDisplay(
		fmt.Sprintf("  %s %s %s %s",
			padRight("TYPE", kindW),
			padRight("NAME", nameW),
			padRight("CLONED", reposW),
			padRight("DETAILS", infoW),
		), w)))

	listRows := maxInt(1, h-1)
	start := m.groupOffset
	if m.groupCursor < start {
		start = m.groupCursor
	}
	if m.groupCursor >= start+listRows {
		start = m.groupCursor - listRows + 1
	}
	end := minInt(len(m.snap.Groups), start+listRows)

	for i := start; i < end; i++ {
		g := m.snap.Groups[i]
		mark := " "
		if i == m.groupCursor {
			mark = ">"
		}
		clonedStr := fmt.Sprintf("%d/%d", g.ClonedRepos, g.TotalRepos)
		var detail string
		switch g.Kind {
		case "vgroup":
			detail = "groups: " + strings.Join(g.Members, ", ")
		case "group":
			detail = fmt.Sprintf("res:%s  path:%s", emptyDash(g.Resource), emptyDash(g.Path))
		case "resource":
			detail = fmt.Sprintf("%s  %s", emptyDash(g.Provider), emptyDash(g.URL))
		}
		if !g.Enabled {
			detail += " [disabled]"
		}
		plain := fmt.Sprintf("%s %s %s %s %s",
			mark,
			padRight(g.Kind, kindW),
			padRight(g.Name, nameW),
			padRight(clonedStr, reposW),
			padRight(detail, infoW),
		)
		if i == m.groupCursor {
			lines = append(lines, styleSelectedRow.Render(padRight(plain, w)))
		} else {
			lines = append(lines, plain)
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderServicesView(w, h int) string {
	if m.snap == nil || len(m.snap.Services) == 0 {
		return styleMuted.Render("No services found.\nDeclare services under `services:` in .grepom.yml or run `grepom svc run -- <cmd>`.")
	}

	nameW := 16
	statusW := 10
	pidW := 8
	cmdW := maxInt(14, w-nameW-statusW-pidW-8)

	var lines []string
	lines = append(lines, styleBold.Render(truncateDisplay(
		fmt.Sprintf("  %s %s %s %s",
			padRight("SERVICE", nameW),
			padRight("STATUS", statusW),
			padRight("PID", pidW),
			padRight("COMMAND / CWD", cmdW),
		), w)))

	listRows := maxInt(1, h-1)
	start := m.svcOffset
	if m.svcCursor < start {
		start = m.svcCursor
	}
	if m.svcCursor >= start+listRows {
		start = m.svcCursor - listRows + 1
	}
	end := minInt(len(m.snap.Services), start+listRows)

	for i := start; i < end; i++ {
		s := m.snap.Services[i]
		mark := " "
		if i == m.svcCursor {
			mark = ">"
		}
		pid := "-"
		if s.PID > 0 {
			pid = fmt.Sprintf("%d", s.PID)
		}
		meta := s.Command
		if meta == "" {
			meta = s.Cwd
		}
		if i == m.svcCursor {
			plain := fmt.Sprintf("%s %s %s %s %s",
				mark,
				padRight(s.Name, nameW),
				padRight(s.Status, statusW),
				padRight(pid, pidW),
				padRight(meta, cmdW),
			)
			lines = append(lines, styleSelectedRow.Render(padRight(plain, w)))
		} else {
			statusStyled := styleMuted.Render(padRight(s.Status, statusW))
			switch s.Status {
			case "running":
				statusStyled = styleSuccess.Render(padRight(s.Status, statusW))
			case "exited":
				statusStyled = styleWarning.Render(padRight(s.Status, statusW))
			}
			lines = append(lines, fmt.Sprintf("%s %s %s %s %s",
				mark,
				padRight(s.Name, nameW),
				statusStyled,
				padRight(pid, pidW),
				styleMuted.Render(padRight(meta, cmdW)),
			))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderActivityView(w, h int) string {
	if len(m.activities) == 0 {
		return styleMuted.Render("No background tasks executed in this session yet.\nTrigger pull (p), clone (c), sync (s), or scan (S) from the Repos tab.")
	}

	idW := 5
	statusW := 10
	titleW := 24
	sumW := maxInt(14, w-idW-statusW-titleW-8)

	var lines []string
	lines = append(lines, styleBold.Render(truncateDisplay(
		fmt.Sprintf("  %s %s %s %s",
			padRight("ID", idW),
			padRight("STATUS", statusW),
			padRight("TASK", titleW),
			padRight("SUMMARY", sumW),
		), w)))

	listRows := maxInt(1, h-1)
	start := m.activityOffset
	if m.activityCursor < start {
		start = m.activityCursor
	}
	if m.activityCursor >= start+listRows {
		start = m.activityCursor - listRows + 1
	}
	end := minInt(len(m.activities), start+listRows)

	for i := start; i < end; i++ {
		a := m.activities[i]
		mark := " "
		if i == m.activityCursor {
			mark = ">"
		}
		sum := a.Summary
		if a.Status == "running" {
			sum = fmt.Sprintf("%s %d/%d %s", renderProgressBar(a.Done, a.Total, 10), a.Done, a.Total, a.Current)
		}
		plain := fmt.Sprintf("%s %s %s %s %s",
			mark,
			padRight(fmt.Sprintf("#%d", a.ID), idW),
			padRight(a.Status, statusW),
			padRight(a.Title, titleW),
			padRight(sum, sumW),
		)
		if i == m.activityCursor {
			lines = append(lines, styleSelectedRow.Render(padRight(plain, w)))
		} else {
			lines = append(lines, plain)
		}
	}
	return strings.Join(lines, "\n")
}

// --- Modal rendering ---

func (m Model) renderWithModal(w, h int) string {
	modalW := minInt(w-4, 88)
	if modalW < 30 {
		modalW = maxInt(20, w-2)
	}
	innerW := maxInt(16, modalW-6)
	bodyH := maxInt(4, h-8)

	var content string
	switch m.modal {
	case ModalHelp:
		content = m.renderHelpModal(innerW, bodyH)
	case ModalPalette:
		content = m.renderPaletteModal(innerW, bodyH)
	case ModalConfirm:
		content = m.renderConfirmModal(innerW, bodyH)
	case ModalForm:
		content = m.renderFormModal(innerW)
	case ModalText:
		content = m.renderTextModal(innerW, bodyH)
	case ModalPipelines:
		content = m.renderPipelinesModal(innerW, bodyH)
	}

	box := styleModal.Width(modalW).Render(content)
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}

func (m Model) renderPaletteModal(innerW, bodyH int) string {
	var lines []string
	lines = append(lines, styleBold.Render("Command Palette"))
	lines = append(lines, stylePrimary.Render("> ")+m.paletteInput.Render(true, innerW-3))
	lines = append(lines, styleMuted.Render(strings.Repeat("─", innerW)))

	items := m.filteredPaletteActions()
	if len(items) == 0 {
		lines = append(lines, styleMuted.Render("No matching commands."))
	} else {
		maxRows := maxInt(3, bodyH-4)
		start := 0
		if m.paletteCur >= maxRows {
			start = m.paletteCur - maxRows + 1
		}
		end := minInt(len(items), start+maxRows)
		hintW := 24
		titleW := maxInt(14, innerW-hintW-4)
		for i := start; i < end; i++ {
			it := items[i]
			mark := " "
			if i == m.paletteCur {
				mark = ">"
			}
			row := fmt.Sprintf("%s %s %s", mark, padRight(it.Title, titleW), padRight(it.CLIHint, hintW))
			if i == m.paletteCur {
				lines = append(lines, styleSelectedRow.Render(padRight(row, innerW)))
			} else {
				lines = append(lines, fmt.Sprintf("%s %s %s", mark, padRight(it.Title, titleW), styleMuted.Render(padRight(it.CLIHint, hintW))))
			}
		}
	}
	lines = append(lines, "", styleMuted.Render("Enter run  ·  ↑/↓ move  ·  Esc close"))
	return strings.Join(lines, "\n")
}

func (m Model) renderConfirmModal(innerW, bodyH int) string {
	cm := m.confirm
	if cm == nil {
		return ""
	}
	var lines []string
	lines = append(lines, styleWarning.Render(styleBold.Render(cm.Title)))
	lines = append(lines, "", truncateDisplay(cm.Message, innerW))
	if len(cm.Details) > 0 {
		lines = append(lines, "")
		maxDet := maxInt(3, bodyH-6)
		for i, d := range cm.Details {
			if i >= maxDet {
				lines = append(lines, styleMuted.Render(fmt.Sprintf("... (%d more line(s))", len(cm.Details)-maxDet)))
				break
			}
			lines = append(lines, truncateDisplay(d, innerW))
		}
	}
	label := cm.ConfirmLabel
	if label == "" {
		label = "Confirm"
	}
	lines = append(lines, "", styleKeyHint.Render("[y / Enter] "+label)+"   "+styleMuted.Render("[n / Esc] Cancel"))
	return strings.Join(lines, "\n")
}

func (m Model) renderFormModal(innerW int) string {
	f := m.form
	if f == nil {
		return ""
	}
	var lines []string
	lines = append(lines, styleBold.Render(f.Title))
	if f.Description != "" {
		for _, dl := range strings.Split(f.Description, "\n") {
			lines = append(lines, styleMuted.Render(truncateDisplay(dl, innerW)))
		}
	}
	lines = append(lines, "")

	labelW := 18
	valW := maxInt(12, innerW-labelW-4)
	for i, field := range f.Fields {
		focused := i == f.Focus
		mark := " "
		if focused {
			mark = stylePrimary.Render(">")
		}
		var val string
		switch field.Kind {
		case fieldBool:
			if field.BoolVal {
				val = "[x] yes"
			} else {
				val = "[ ] no"
			}
			if focused {
				val += " (Space to toggle)"
			}
		case fieldSelect:
			cur := field.Value()
			if focused {
				val = fmt.Sprintf("< %s > (←/→)", cur)
			} else {
				val = cur
			}
		default:
			val = field.Input.Render(focused, valW)
		}
		req := ""
		if field.Required {
			req = "*"
		}
		lines = append(lines, fmt.Sprintf("%s %s %s", mark, padRight(field.Label+req+":", labelW), val))
	}

	if f.ErrMsg != "" {
		lines = append(lines, "", styleDanger.Render("✗ "+f.ErrMsg))
	}
	submit := f.SubmitLabel
	if submit == "" {
		submit = "Submit"
	}
	lines = append(lines, "", styleMuted.Render(fmt.Sprintf("Tab/↑/↓ move · Enter/Ctrl+S %s · Esc cancel", submit)))
	return strings.Join(lines, "\n")
}

func (m Model) renderTextModal(innerW, bodyH int) string {
	tv := m.textView
	tv.Clamp(bodyH - 4)
	var lines []string
	lines = append(lines, styleBold.Render(truncateDisplay(tv.Title, innerW)))
	if tv.Subtitle != "" {
		lines = append(lines, styleMuted.Render(truncateDisplay(tv.Subtitle, innerW)))
	}
	lines = append(lines, styleMuted.Render(strings.Repeat("─", innerW)))

	viewH := maxInt(3, bodyH-4)
	if len(tv.Lines) == 0 {
		lines = append(lines, styleMuted.Render("(empty)"))
	} else {
		end := minInt(len(tv.Lines), tv.Offset+viewH)
		for i := tv.Offset; i < end; i++ {
			lines = append(lines, truncateDisplay(tv.Lines[i], innerW))
		}
	}
	lines = append(lines, "", styleMuted.Render("j/k scroll  ·  PgUp/PgDn page  ·  Esc/q close"))
	return strings.Join(lines, "\n")
}

func (m Model) renderPipelinesModal(innerW, bodyH int) string {
	pm := m.pipelines
	if pm == nil {
		return ""
	}
	var lines []string
	title := fmt.Sprintf("CI/CD Pipelines: %s", pm.Repo.Repo.Name)
	if pm.Watching {
		title += fmt.Sprintf("  [WATCHING #%d]", pm.WatchID)
	}
	lines = append(lines, styleBold.Render(truncateDisplay(title, innerW)))
	lines = append(lines, styleMuted.Render(strings.Repeat("─", innerW)))

	switch {
	case pm.Loading:
		lines = append(lines, "Loading pipelines...")
	case pm.ErrMsg != "":
		lines = append(lines, styleDanger.Render("✗ "+pm.ErrMsg))
	case len(pm.Pipelines) == 0:
		lines = append(lines, styleMuted.Render("No pipelines found."))
	default:
		maxRows := maxInt(3, bodyH-5)
		for i, p := range pm.Pipelines {
			if i >= maxRows {
				break
			}
			mark := " "
			if i == pm.Cursor {
				mark = ">"
			}
			row := fmt.Sprintf("%s #%-6d %-14s %-8s %-14s %s",
				mark,
				p.ID,
				truncateDisplay(p.Branch, 14),
				truncateDisplay(p.SHA, 8),
				cicd.FormatStatus(p.Status),
				cicd.FormatDuration(p.Duration),
			)
			if i == pm.Cursor {
				lines = append(lines, styleSelectedRow.Render(padRight(row, innerW)))
			} else {
				lines = append(lines, truncateDisplay(row, innerW))
			}
		}
		if pm.Cursor >= 0 && pm.Cursor < len(pm.Pipelines) && pm.Pipelines[pm.Cursor].URL != "" {
			lines = append(lines, "", styleMuted.Render("URL: "+truncateDisplay(pm.Pipelines[pm.Cursor].URL, innerW-5)))
		}
	}

	lines = append(lines, "", styleMuted.Render("j/k select  ·  w toggle watch (5s)  ·  r refresh  ·  Esc close"))
	return strings.Join(lines, "\n")
}

func (m Model) renderHelpModal(innerW, bodyH int) string {
	all := []string{
		"Navigation:",
		"  1 / 2 / 3 / 4    Switch tab (Repos / Groups / Services / Activity)",
		"  Tab / Shift+Tab  Cycle tabs",
		"  j / k / ↑ / ↓    Move cursor",
		"  : / Ctrl+P       Open Command Palette (search all actions + CLI hints)",
		"  ?                Toggle this help",
		"  Ctrl+X           Cancel running background task",
		"  q / Ctrl+C       Quit",
		"",
		"Repos Tab:",
		"  /                Live fuzzy search (Enter apply, Esc clear)",
		"  g                Cycle scope (All / Virtual Groups / Groups / Resources)",
		"  f                Cycle status filter (All / Attention / Dirty / Ahead / Behind / Missing / Clean)",
		"  Space / a        Toggle select / Select all visible repos",
		"  Enter            Toggle/open repository detail view",
		"  p / P            Safe pull / Force pull (confirms first)",
		"  c                Clone selected or missing repositories",
		"  s                Sync remote metadata for current scope",
		"  S                Scan selected repo(s) for secrets (workspace)",
		"  u                Safe push (scan secrets first, then git push)",
		"  m                Create Merge Request / Pull Request",
		"  w                List & live-watch CI/CD pipelines",
		"  t                Preview & create next version tag",
		"  y / G            Copy path / Jump to repo dir (with gtui shell helper)",
		"  r                Refresh git status asynchronously",
		"  i                Initialize .grepom.yml config",
		"",
		"Services Tab:",
		"  u / Enter        Start configured service",
		"  s / S            Stop (SIGTERM) / Force kill (SIGKILL)",
		"  R / l / d / c    Restart / Live logs / Detail / Clean exited",
	}

	viewH := maxInt(5, bodyH-3)
	off := m.helpOffset
	if off > len(all)-viewH {
		off = maxInt(0, len(all)-viewH)
	}
	end := minInt(len(all), off+viewH)

	var lines []string
	lines = append(lines, styleBold.Render("grepom TUI Keyboard Shortcuts"))
	lines = append(lines, styleMuted.Render(strings.Repeat("─", innerW)))
	for i := off; i < end; i++ {
		lines = append(lines, truncateDisplay(all[i], innerW))
	}
	lines = append(lines, "", styleMuted.Render("j/k scroll  ·  Esc / ? / q close"))
	return strings.Join(lines, "\n")
}

func fitHeight(s string, targetH int) string {
	if targetH <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > targetH {
		lines = lines[:targetH]
	}
	for len(lines) < targetH {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
