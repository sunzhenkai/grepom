package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/wii/grepom/cicd"
)

// Init kicks off non-blocking workspace loading on TUI startup.
func (m Model) Init() tea.Cmd {
	return m.loadWorkspaceCmd()
}

func (m Model) loadWorkspaceCmd() tea.Cmd {
	backend := m.backend
	return func() tea.Msg {
		snap, err := backend.LoadWorkspace()
		return workspaceLoadedMsg{snap: snap, err: err}
	}
}

func (m *Model) startStatusRefreshCmd() tea.Cmd {
	if m.snap == nil || len(m.snap.Repos) == 0 {
		m.refreshing = false
		return nil
	}
	if m.refreshCancel != nil {
		m.refreshCancel()
	}
	m.refreshGen++
	gen := m.refreshGen
	m.refreshing = true
	m.refreshDone = 0
	m.refreshTotal = len(m.snap.Repos)

	ctx, cancel := context.WithCancel(m.ctx)
	m.refreshCancel = cancel

	reposCopy := append([]RepoItem(nil), m.snap.Repos...)
	ch := make(chan tea.Msg, 64)
	backend := m.backend

	go func() {
		defer close(ch)
		_ = backend.RefreshStatuses(ctx, reposCopy, func(u StatusUpdate) {
			uCopy := u
			select {
			case ch <- statusStreamMsg{gen: gen, update: &uCopy, ch: ch}:
			case <-ctx.Done():
			}
		})
		select {
		case ch <- statusStreamMsg{gen: gen, done: true}:
		case <-ctx.Done():
		}
	}()

	return waitChanCmd(ch)
}

func (m *Model) startJob(title string, fn func(ctx context.Context, progress ProgressCallback) jobDoneMsg) tea.Cmd {
	m.nextJobID++
	jobID := m.nextJobID
	ctx, cancel := context.WithCancel(m.ctx)

	rec := &ActivityRecord{
		ID:        jobID,
		Title:     title,
		Status:    "running",
		StartedAt: NowFunc(),
		cancel:    cancel,
	}
	m.activities = append([]*ActivityRecord{rec}, m.activities...)
	if len(m.activities) > 100 {
		m.activities = m.activities[:100]
	}

	ch := make(chan tea.Msg, 64)
	go func() {
		defer close(ch)
		progress := func(u ProgressUpdate) {
			select {
			case ch <- jobProgressMsg{jobID: jobID, update: u, ch: ch}:
			case <-ctx.Done():
			}
		}
		done := fn(ctx, progress)
		done.jobID = jobID
		ch <- done
	}()

	return waitChanCmd(ch)
}

func (m *Model) findActivity(id int) *ActivityRecord {
	for _, a := range m.activities {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// Update handles all Bubble Tea messages, keyboard inputs, modals, and async jobs.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case workspaceLoadedMsg:
		m.loadingWorkspace = false
		if msg.err != nil {
			m.loadErr = msg.err.Error()
			m.setToast(toastError, "Failed to load workspace: %v", msg.err)
			return m, nil
		}
		m.loadErr = ""
		m.snap = msg.snap
		m.rebuildScopes()
		m.clampCursors()
		if m.snap.Standalone {
			if m.snap.StandaloneGit {
				m.setToast(toastInfo, "Standalone git mode (%s). Press : for commands or i to init .grepom.yml.", m.snap.Repos[0].Repo.Name)
			} else {
				m.setToast(toastInfo, "No .grepom.yml found. Press i to initialize or : for commands.")
			}
		}
		return m, m.startStatusRefreshCmd()

	case statusStreamMsg:
		if msg.gen != m.refreshGen {
			// Discard stale status update from a superseded refresh generation.
			if !msg.done && msg.ch != nil {
				return m, waitChanCmd(msg.ch)
			}
			return m, nil
		}
		if msg.done {
			m.refreshing = false
			return m, nil
		}
		if msg.update != nil && m.snap != nil {
			for i := range m.snap.Repos {
				if m.snap.Repos[i].FullPath == msg.update.FullPath {
					m.snap.Repos[i].Status = msg.update.Status
					m.snap.Repos[i].StatusReady = true
					break
				}
			}
			m.refreshDone++
			m.clampCursors()
		}
		return m, waitChanCmd(msg.ch)

	case jobProgressMsg:
		if rec := m.findActivity(msg.jobID); rec != nil {
			rec.Done = msg.update.Done
			rec.Total = msg.update.Total
			rec.Current = msg.update.Current
			if msg.update.Line != "" {
				rec.Lines = append(rec.Lines, msg.update.Line)
			}
		}
		return m, waitChanCmd(msg.ch)

	case jobDoneMsg:
		return m.handleJobDone(msg)

	case servicesRefreshedMsg:
		if msg.err != nil {
			m.setToast(toastError, "Services error: %v", msg.err)
			return m, nil
		}
		if m.snap != nil {
			m.snap.Services = msg.services
			m.clampCursors()
		}
		if msg.toast != "" {
			m.setToast(toastSuccess, "%s", msg.toast)
		}
		return m, nil

	case serviceLogTickMsg:
		if m.modal != ModalText || m.textView.FollowPath == "" || m.textView.FollowPath != msg.path {
			return m, nil
		}
		backend := m.backend
		path := m.textView.FollowPath
		offset := m.textView.FollowPos
		return m, func() tea.Msg {
			chunk, err := backend.FollowServiceLogs(path, offset)
			return serviceLogChunkMsg{path: path, chunk: chunk, err: err}
		}

	case serviceLogChunkMsg:
		if m.modal != ModalText || m.textView.FollowPath != msg.path {
			return m, nil
		}
		if msg.err == nil {
			m.textView.FollowPos = msg.chunk.Offset
			if len(msg.chunk.Lines) > 0 {
				atBottom := m.textView.Offset >= maxInt(0, len(m.textView.Lines)-m.modalBodyHeight())
				m.textView.Lines = append(m.textView.Lines, msg.chunk.Lines...)
				if len(m.textView.Lines) > 500 {
					m.textView.Lines = m.textView.Lines[len(m.textView.Lines)-500:]
				}
				if atBottom {
					m.textView.ScrollToBottom(m.modalBodyHeight())
				}
			}
		}
		return m, scheduleServiceLogTick(msg.path)

	case pipelineWatchTickMsg:
		if m.modal != ModalPipelines || m.pipelines == nil || !m.pipelines.Watching || m.pipelines.WatchGen != msg.gen {
			return m, nil
		}
		backend := m.backend
		repoItem := m.pipelines.Repo
		watchID := m.pipelines.WatchID
		gen := msg.gen
		ctx := m.ctx
		return m, func() tea.Msg {
			p, err := backend.GetPipeline(ctx, repoItem, watchID)
			return pipelineUpdatedMsg{gen: gen, pipeline: p, err: err}
		}

	case pipelineUpdatedMsg:
		if m.modal != ModalPipelines || m.pipelines == nil || m.pipelines.WatchGen != msg.gen {
			return m, nil
		}
		if msg.err != nil {
			m.pipelines.ErrMsg = msg.err.Error()
			m.pipelines.Watching = false
			return m, nil
		}
		m.pipelines.ErrMsg = ""
		m.pipelines.LastUpdated = NowFunc()
		if msg.pipeline != nil {
			replaced := false
			for i := range m.pipelines.Pipelines {
				if m.pipelines.Pipelines[i].ID == msg.pipeline.ID {
					m.pipelines.Pipelines[i] = *msg.pipeline
					replaced = true
					break
				}
			}
			if !replaced {
				m.pipelines.Pipelines = append([]cicd.Pipeline{*msg.pipeline}, m.pipelines.Pipelines...)
			}
			if msg.pipeline.Status.IsTerminal() {
				m.pipelines.Watching = false
				m.setToast(toastInfo, "Pipeline #%d finished: %s", msg.pipeline.ID, msg.pipeline.Status)
				return m, nil
			}
		}
		if m.pipelines.Watching {
			return m, schedulePipelineWatchTick(msg.gen)
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

func (m Model) handleJobDone(msg jobDoneMsg) (tea.Model, tea.Cmd) {
	rec := m.findActivity(msg.jobID)
	if rec != nil {
		rec.EndedAt = NowFunc()
		if len(msg.lines) > 0 {
			rec.Lines = msg.lines
		}
		rec.Summary = msg.summary
		switch {
		case msg.err == context.Canceled:
			rec.Status = "canceled"
			if rec.Summary == "" {
				rec.Summary = "Canceled"
			}
		case msg.err != nil:
			rec.Status = "error"
			if rec.Summary == "" {
				rec.Summary = msg.err.Error()
			}
		default:
			rec.Status = "done"
			if rec.Total > 0 {
				rec.Done = rec.Total
			}
		}
	}

	// Structured payload reactions
	if msg.err != nil && msg.err != context.Canceled {
		m.setToast(toastError, "%s", msg.err.Error())
		if msg.pipeRepo != nil && m.modal == ModalPipelines && m.pipelines != nil {
			m.pipelines.Loading = false
			m.pipelines.ErrMsg = msg.err.Error()
		}
		return m, nil
	}

	switch {
	case msg.scan != nil:
		m.openScanResultModal(msg.scan)
		if len(msg.scan.Findings) == 0 {
			m.setToast(toastSuccess, "Scan clean across %d repo(s) (ignored %d)", msg.scan.ScannedRepos, msg.scan.IgnoredCount)
		} else {
			m.setToast(toastWarn, "Scan found %d secret finding(s)", len(msg.scan.Findings))
		}
	case msg.push != nil:
		if msg.push.BlockedBySecrets && msg.pushRepo != nil {
			details := formatScanLines(msg.push.Scan)
			m.confirm = &ConfirmModal{
				Title:        fmt.Sprintf("Secrets Detected — Push Blocked (%s)", msg.push.RepoName),
				Message:      fmt.Sprintf("Found %d potential secret(s). Force push anyway?", len(msg.push.Scan.Findings)),
				Details:      details,
				ConfirmLabel: "Force Push",
				Action:       "force-push",
				TargetRepo:   msg.pushRepo,
			}
			m.modal = ModalConfirm
			m.setToast(toastWarn, "Push blocked: %d secret(s) detected", len(msg.push.Scan.Findings))
		} else {
			m.setToast(toastSuccess, "Pushed %s", msg.push.RepoName)
		}
	case msg.mrDraft != nil:
		m.openMRFormModal(msg.mrDraft)
	case msg.mrRes != nil:
		lines := []string{
			fmt.Sprintf("Title: %s", msg.mrRes.Title),
			fmt.Sprintf("URL:   %s", msg.mrRes.URL),
		}
		title := fmt.Sprintf("%s Created", msg.mrRes.Label)
		if msg.mrRes.AlreadyExists {
			title = fmt.Sprintf("%s #%d Already Exists", msg.mrRes.Label, msg.mrRes.Number)
		} else if msg.mrRes.OpenedWeb {
			title = fmt.Sprintf("Opened %s in Browser", msg.mrRes.Label)
		} else if msg.mrRes.Number > 0 {
			title = fmt.Sprintf("%s #%d Created", msg.mrRes.Label, msg.mrRes.Number)
		}
		m.openTextModal(title, "", lines)
		m.setToast(toastSuccess, "%s: %s", title, msg.mrRes.URL)
	case msg.tagPrev != nil:
		m.openTagFormModal(msg.tagPrev)
	case msg.tagRes != nil:
		m.setToast(toastSuccess, "Created tag %s (pushed=%v)", msg.tagRes.Tag, msg.tagRes.Pushed)
	case msg.prunePrev != nil:
		m.openPruneConfirmModal(msg.prunePrev, msg.pruneScope, msg.pruneForce)
	case msg.dedupPrev != nil:
		m.openDedupConfirmModal(msg.dedupPrev, msg.dedupScope)
	case msg.pipeRepo != nil:
		if m.pipelines == nil {
			m.pipelines = &PipelinesModal{Repo: *msg.pipeRepo}
		}
		m.pipelines.Loading = false
		m.pipelines.Pipelines = msg.pipelines
		m.pipelines.Cursor = 0
		m.pipelines.ErrMsg = ""
		m.pipelines.LastUpdated = NowFunc()
		m.modal = ModalPipelines
	default:
		if msg.summary != "" {
			if msg.err == context.Canceled {
				m.setToast(toastWarn, "%s", msg.summary)
			} else {
				m.setToast(toastSuccess, "%s", msg.summary)
			}
		}
	}

	var cmds []tea.Cmd
	if msg.reload {
		cmds = append(cmds, m.loadWorkspaceCmd())
	} else if msg.refresh {
		cmds = append(cmds, m.startStatusRefreshCmd())
	}
	return m, tea.Batch(cmds...)
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Always allow Ctrl+C to quit cleanly.
	if msg.Type == tea.KeyCtrlC {
		m.cancelAll()
		m.quitting = true
		return m, tea.Quit
	}

	// Route to active modal first.
	if m.modal != ModalNone {
		return m.handleModalKey(msg)
	}

	// Route to search bar when focused.
	if m.searching {
		switch msg.Type {
		case tea.KeyEsc:
			m.searching = false
			m.searchInput.SetValue("")
			m.clampCursors()
			return m, nil
		case tea.KeyEnter:
			m.searching = false
			m.clampCursors()
			return m, nil
		default:
			if m.searchInput.Update(msg) {
				m.repoCursor = 0
				m.repoOffset = 0
				m.clampCursors()
			}
			return m, nil
		}
	}

	// Global shortcuts
	switch msg.String() {
	case "q":
		m.cancelAll()
		m.quitting = true
		return m, tea.Quit
	case "?":
		m.modal = ModalHelp
		m.helpOffset = 0
		return m, nil
	case ":", "ctrl+p":
		m.modal = ModalPalette
		m.paletteInput.SetValue("")
		m.paletteCur = 0
		return m, nil
	case "ctrl+x":
		return m.cancelRunningActivity()
	case "1":
		m.tab = TabRepos
		return m, nil
	case "2":
		m.tab = TabGroups
		return m, nil
	case "3":
		m.tab = TabServices
		return m, m.refreshServicesCmd("")
	case "4":
		m.tab = TabActivity
		return m, nil
	case "tab":
		m.tab = (m.tab + 1) % 4
		if m.tab == TabServices {
			return m, m.refreshServicesCmd("")
		}
		return m, nil
	case "shift+tab":
		m.tab = (m.tab + 3) % 4
		if m.tab == TabServices {
			return m, m.refreshServicesCmd("")
		}
		return m, nil
	}

	switch m.tab {
	case TabRepos:
		return m.handleReposKey(msg)
	case TabGroups:
		return m.handleGroupsKey(msg)
	case TabServices:
		return m.handleServicesKey(msg)
	case TabActivity:
		return m.handleActivityKey(msg)
	}
	return m, nil
}

func (m Model) cancelRunningActivity() (tea.Model, tea.Cmd) {
	for _, a := range m.activities {
		if a.Status == "running" && a.cancel != nil {
			a.cancel()
			a.Status = "canceled"
			a.Summary = "Canceled by user"
			m.setToast(toastWarn, "Canceled task: %s", a.Title)
			return m, nil
		}
	}
	m.setToast(toastInfo, "No running background task to cancel.")
	return m, nil
}

func (m Model) handleReposKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	visible := m.visibleRepos()
	switch msg.String() {
	case "j", "down":
		if m.repoCursor < len(visible)-1 {
			m.repoCursor++
		}
		return m, nil
	case "k", "up":
		if m.repoCursor > 0 {
			m.repoCursor--
		}
		return m, nil
	case "pgdown", "ctrl+d":
		m.repoCursor += 10
		m.clampCursors()
		return m, nil
	case "pgup", "ctrl+u":
		m.repoCursor -= 10
		m.clampCursors()
		return m, nil
	case "home":
		m.repoCursor = 0
		m.repoOffset = 0
		return m, nil
	case "end":
		if len(visible) > 0 {
			m.repoCursor = len(visible) - 1
		}
		return m, nil
	case "/":
		m.searching = true
		return m, nil
	case "esc":
		if m.searchInput.Value != "" {
			m.searchInput.SetValue("")
			m.clampCursors()
			return m, nil
		}
		if len(m.selected) > 0 {
			m.selected = make(map[string]bool)
			m.setToast(toastInfo, "Cleared selection")
			return m, nil
		}
		if m.showDetail {
			m.showDetail = false
		}
		return m, nil
	case "g":
		if len(m.scopeList) > 1 {
			m.scopeIdx = (m.scopeIdx + 1) % len(m.scopeList)
			m.repoCursor = 0
			m.repoOffset = 0
			m.clampCursors()
			m.setToast(toastInfo, "Scope: %s", m.activeScope().Label())
		}
		return m, nil
	case "f":
		m.statusFilter = m.statusFilter.Next()
		m.repoCursor = 0
		m.repoOffset = 0
		m.clampCursors()
		m.setToast(toastInfo, "Status filter: %s", m.statusFilter.Label())
		return m, nil
	case " ":
		if cur := m.currentRepo(); cur != nil {
			if m.selected[cur.FullPath] {
				delete(m.selected, cur.FullPath)
			} else {
				m.selected[cur.FullPath] = true
			}
		}
		return m, nil
	case "a":
		if len(visible) == 0 {
			return m, nil
		}
		allSelected := true
		for _, r := range visible {
			if !m.selected[r.FullPath] {
				allSelected = false
				break
			}
		}
		if allSelected {
			for _, r := range visible {
				delete(m.selected, r.FullPath)
			}
			m.setToast(toastInfo, "Deselected visible repos")
		} else {
			for _, r := range visible {
				m.selected[r.FullPath] = true
			}
			m.setToast(toastInfo, "Selected %d visible repo(s)", len(visible))
		}
		return m, nil
	case "enter":
		if cur := m.currentRepo(); cur != nil {
			if m.width < 100 {
				m.showDetail = !m.showDetail
			} else {
				m.openTextModal("Repository Details: "+cur.Repo.Name, cur.FullPath, formatRepoDetailLines(*cur))
			}
		}
		return m, nil
	case "r":
		m.setToast(toastInfo, "Refreshing repository statuses...")
		return m, m.startStatusRefreshCmd()
	case "i":
		m.openInitFormModal()
		return m, nil
	case "y":
		if cur := m.currentRepo(); cur != nil {
			if m.opts.PrintDir {
				copyOSC52(os.Stderr, cur.FullPath)
			} else {
				copyOSC52(os.Stdout, cur.FullPath)
			}
			m.setToast(toastInfo, "Path: %s", cur.FullPath)
		}
		return m, nil
	case "G":
		if cur := m.currentRepo(); cur != nil {
			if m.opts.PrintDir {
				m.jumpDir = cur.FullPath
				m.cancelAll()
				m.quitting = true
				return m, tea.Quit
			}
			m.setToast(toastInfo, `Path: %s  (enable cd-on-exit via: eval "$(grepom tui --shell)")`, cur.FullPath)
		}
		return m, nil
	case "p":
		return m.triggerPull(m.actionTargetRepos(), false)
	case "P":
		targets := m.actionTargetRepos()
		if len(targets) == 0 {
			m.setToast(toastWarn, "No repository selected.")
			return m, nil
		}
		m.confirm = &ConfirmModal{
			Title:        "Confirm Force Pull",
			Message:      fmt.Sprintf("Run `git pull` on %d repo(s) skipping clean/default-branch safety checks?", len(targets)),
			Details:      repoNamesList(targets, 8),
			ConfirmLabel: "Force Pull",
			Action:       "force-pull",
			TargetRepos:  targets,
		}
		m.modal = ModalConfirm
		return m, nil
	case "c":
		return m.triggerCloneAction()
	case "s":
		return m.triggerSync(m.activeScope())
	case "S":
		return m.triggerScan(m.actionTargetRepos(), false)
	case "u":
		cur := m.currentRepo()
		if cur == nil {
			m.setToast(toastWarn, "No repository selected.")
			return m, nil
		}
		return m.triggerSafePush(*cur, false)
	case "m":
		cur := m.currentRepo()
		if cur == nil {
			m.setToast(toastWarn, "No repository selected.")
			return m, nil
		}
		return m.triggerPrepareMR(*cur)
	case "w":
		cur := m.currentRepo()
		if cur == nil {
			m.setToast(toastWarn, "No repository selected.")
			return m, nil
		}
		return m.triggerOpenPipelines(*cur)
	case "t":
		cur := m.currentRepo()
		if cur == nil {
			m.setToast(toastWarn, "No repository selected.")
			return m, nil
		}
		return m.triggerPreviewTag(*cur, false)
	}
	return m, nil
}

func (m Model) handleGroupsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	count := 0
	if m.snap != nil {
		count = len(m.snap.Groups)
	}
	switch msg.String() {
	case "j", "down":
		if m.groupCursor < count-1 {
			m.groupCursor++
		}
		return m, nil
	case "k", "up":
		if m.groupCursor > 0 {
			m.groupCursor--
		}
		return m, nil
	case "enter":
		if g := m.currentGroup(); g != nil {
			m.setScope(ScopeFilter{Kind: g.Kind, Name: g.Name})
			m.tab = TabRepos
			m.setToast(toastInfo, "Filtered Repos to %s:%s", g.Kind, g.Name)
		}
		return m, nil
	case "s":
		if g := m.currentGroup(); g != nil {
			return m.triggerSync(ScopeFilter{Kind: g.Kind, Name: g.Name})
		}
		return m, nil
	case "c":
		if g := m.currentGroup(); g != nil {
			repos := m.reposForScope(ScopeFilter{Kind: g.Kind, Name: g.Name})
			return m.triggerClone(repos)
		}
		return m, nil
	case "p":
		if g := m.currentGroup(); g != nil {
			repos := m.reposForScope(ScopeFilter{Kind: g.Kind, Name: g.Name})
			return m.triggerPull(repos, false)
		}
		return m, nil
	case "S":
		if g := m.currentGroup(); g != nil {
			repos := m.reposForScope(ScopeFilter{Kind: g.Kind, Name: g.Name})
			return m.triggerScan(repos, false)
		}
		return m, nil
	case "r":
		m.setToast(toastInfo, "Reloading workspace...")
		return m, m.loadWorkspaceCmd()
	}
	return m, nil
}

func (m Model) handleServicesKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	count := 0
	if m.snap != nil {
		count = len(m.snap.Services)
	}
	switch msg.String() {
	case "j", "down":
		if m.svcCursor < count-1 {
			m.svcCursor++
		}
		return m, nil
	case "k", "up":
		if m.svcCursor > 0 {
			m.svcCursor--
		}
		return m, nil
	case "r":
		return m, m.refreshServicesCmd("Refreshed services")
	case "u", "enter":
		svc := m.currentService()
		if svc == nil {
			m.setToast(toastWarn, "No service selected.")
			return m, nil
		}
		backend := m.backend
		name := svc.Name
		return m, func() tea.Msg {
			rec, err := backend.StartService(name)
			if err != nil {
				return servicesRefreshedMsg{err: err}
			}
			list, listErr := backend.ListServices()
			return servicesRefreshedMsg{services: list, err: listErr, toast: fmt.Sprintf("Started %s (pid %d)", rec.Name, rec.PID)}
		}
	case "s", "S":
		svc := m.currentService()
		if svc == nil {
			m.setToast(toastWarn, "No service selected.")
			return m, nil
		}
		force := msg.String() == "S"
		backend := m.backend
		name := svc.Name
		return m, func() tea.Msg {
			if err := backend.StopService(name, force); err != nil {
				return servicesRefreshedMsg{err: err}
			}
			list, listErr := backend.ListServices()
			label := "Stopped"
			if force {
				label = "Force-killed"
			}
			return servicesRefreshedMsg{services: list, err: listErr, toast: fmt.Sprintf("%s %s", label, name)}
		}
	case "R":
		svc := m.currentService()
		if svc == nil {
			m.setToast(toastWarn, "No service selected.")
			return m, nil
		}
		backend := m.backend
		name := svc.Name
		return m, func() tea.Msg {
			rec, err := backend.RestartService(name)
			if err != nil {
				return servicesRefreshedMsg{err: err}
			}
			list, listErr := backend.ListServices()
			return servicesRefreshedMsg{services: list, err: listErr, toast: fmt.Sprintf("Restarted %s (pid %d)", rec.Name, rec.PID)}
		}
	case "c":
		backend := m.backend
		return m, func() tea.Msg {
			removed, err := backend.CleanServices()
			if err != nil {
				return servicesRefreshedMsg{err: err}
			}
			list, listErr := backend.ListServices()
			return servicesRefreshedMsg{services: list, err: listErr, toast: fmt.Sprintf("Cleaned %d exited service(s)", removed)}
		}
	case "d":
		svc := m.currentService()
		if svc == nil {
			return m, nil
		}
		lines := []string{
			fmt.Sprintf("Name:       %s", svc.Name),
			fmt.Sprintf("Status:     %s", svc.Status),
			fmt.Sprintf("PID:        %d", svc.PID),
			fmt.Sprintf("Configured: %v", svc.Configured),
			fmt.Sprintf("Cwd:        %s", svc.Cwd),
			fmt.Sprintf("Command:    %s", svc.Command),
			fmt.Sprintf("Log file:   %s", svc.LogPath),
		}
		m.openTextModal("Service Detail: "+svc.Name, "", lines)
		return m, nil
	case "l":
		svc := m.currentService()
		if svc == nil {
			return m, nil
		}
		chunk, err := m.backend.TailServiceLogs(svc.LogPath, 80)
		if err != nil {
			m.setToast(toastError, "Logs: %v", err)
			return m, nil
		}
		m.textView = scrollText{
			Title:      "Service Logs: " + svc.Name,
			Subtitle:   "following (Esc to close)",
			Lines:      chunk.Lines,
			FollowPath: svc.LogPath,
			FollowPos:  chunk.Offset,
		}
		m.textView.ScrollToBottom(m.modalBodyHeight())
		m.modal = ModalText
		return m, scheduleServiceLogTick(svc.LogPath)
	}
	return m, nil
}

func (m Model) handleActivityKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "j", "down":
		if m.activityCursor < len(m.activities)-1 {
			m.activityCursor++
		}
		return m, nil
	case "k", "up":
		if m.activityCursor > 0 {
			m.activityCursor--
		}
		return m, nil
	case "enter":
		if m.activityCursor >= 0 && m.activityCursor < len(m.activities) {
			a := m.activities[m.activityCursor]
			lines := append([]string(nil), a.Lines...)
			if len(lines) == 0 {
				lines = []string{a.Summary}
			}
			m.openTextModal(fmt.Sprintf("Task #%d: %s", a.ID, a.Title), fmt.Sprintf("Status: %s", a.Status), lines)
		}
		return m, nil
	case "C":
		var kept []*ActivityRecord
		for _, a := range m.activities {
			if a.Status == "running" {
				kept = append(kept, a)
			}
		}
		m.activities = kept
		m.clampCursors()
		m.setToast(toastInfo, "Cleared completed activity entries")
		return m, nil
	}
	return m, nil
}

// --- Modal key handling ---

func (m Model) handleModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.modal {
	case ModalHelp:
		switch msg.String() {
		case "esc", "q", "?":
			m.modal = ModalNone
		case "j", "down":
			m.helpOffset++
		case "k", "up":
			if m.helpOffset > 0 {
				m.helpOffset--
			}
		}
		return m, nil

	case ModalText:
		switch msg.String() {
		case "esc", "q", "b":
			m.modal = ModalNone
			m.textView.FollowPath = ""
		case "j", "down":
			m.textView.Offset++
			m.textView.Clamp(m.modalBodyHeight())
		case "k", "up":
			m.textView.Offset--
			m.textView.Clamp(m.modalBodyHeight())
		case "pgdown", "ctrl+d":
			m.textView.Offset += 10
			m.textView.Clamp(m.modalBodyHeight())
		case "pgup", "ctrl+u":
			m.textView.Offset -= 10
			m.textView.Clamp(m.modalBodyHeight())
		case "home":
			m.textView.Offset = 0
		case "end":
			m.textView.ScrollToBottom(m.modalBodyHeight())
		}
		return m, nil

	case ModalPalette:
		filtered := m.filteredPaletteActions()
		switch msg.Type {
		case tea.KeyEsc:
			m.modal = ModalNone
			return m, nil
		case tea.KeyDown, tea.KeyCtrlN:
			if m.paletteCur < len(filtered)-1 {
				m.paletteCur++
			}
			return m, nil
		case tea.KeyUp, tea.KeyCtrlP:
			if m.paletteCur > 0 {
				m.paletteCur--
			}
			return m, nil
		case tea.KeyEnter:
			if len(filtered) > 0 && m.paletteCur >= 0 && m.paletteCur < len(filtered) {
				action := filtered[m.paletteCur]
				m.modal = ModalNone
				return m.executePaletteAction(action.ID)
			}
			m.modal = ModalNone
			return m, nil
		default:
			if m.paletteInput.Update(msg) {
				m.paletteCur = 0
			}
			return m, nil
		}

	case ModalConfirm:
		switch msg.String() {
		case "esc", "n", "N", "q":
			m.modal = ModalNone
			m.confirm = nil
			m.setToast(toastInfo, "Action canceled")
			return m, nil
		case "y", "Y", "enter":
			cm := m.confirm
			m.modal = ModalNone
			m.confirm = nil
			if cm != nil {
				return m.executeConfirmedAction(cm)
			}
			return m, nil
		}
		return m, nil

	case ModalForm:
		return m.handleFormKey(msg)

	case ModalPipelines:
		return m.handlePipelinesKey(msg)
	}
	return m, nil
}

func (m Model) handleFormKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.form
	if f == nil {
		m.modal = ModalNone
		return m, nil
	}
	switch msg.Type {
	case tea.KeyEsc:
		m.modal = ModalNone
		m.form = nil
		return m, nil
	case tea.KeyTab, tea.KeyDown:
		if len(f.Fields) > 0 {
			f.Focus = (f.Focus + 1) % len(f.Fields)
		}
		return m, nil
	case tea.KeyShiftTab, tea.KeyUp:
		if len(f.Fields) > 0 {
			f.Focus = (f.Focus - 1 + len(f.Fields)) % len(f.Fields)
		}
		return m, nil
	case tea.KeyCtrlS:
		return m.submitForm(f)
	case tea.KeyEnter:
		if len(f.Fields) == 0 || f.Focus == len(f.Fields)-1 {
			return m.submitForm(f)
		}
		f.Focus++
		return m, nil
	}

	if f.Focus >= 0 && f.Focus < len(f.Fields) {
		field := &f.Fields[f.Focus]
		switch field.Kind {
		case fieldBool:
			if msg.Type == tea.KeySpace || msg.Type == tea.KeyLeft || msg.Type == tea.KeyRight {
				field.BoolVal = !field.BoolVal
			}
		case fieldSelect:
			if len(field.Options) > 0 {
				switch msg.Type {
				case tea.KeyLeft:
					field.OptionIndex = (field.OptionIndex - 1 + len(field.Options)) % len(field.Options)
				case tea.KeyRight, tea.KeySpace:
					field.OptionIndex = (field.OptionIndex + 1) % len(field.Options)
				}
			}
		default:
			field.Input.Update(msg)
		}
	}
	return m, nil
}

func (m Model) submitForm(f *modalForm) (tea.Model, tea.Cmd) {
	for _, field := range f.Fields {
		if field.Required && field.Value() == "" {
			f.ErrMsg = fmt.Sprintf("%s is required", field.Label)
			return m, nil
		}
	}
	vals := f.fieldMap()
	m.modal = ModalNone
	m.form = nil

	backend := m.backend
	switch f.Kind {
	case "init":
		return m, m.startJob("Init config", func(_ context.Context, _ ProgressCallback) jobDoneMsg {
			p, err := backend.InitConfig(vals["path"], vals["base"])
			if err != nil {
				return jobDoneMsg{err: err}
			}
			return jobDoneMsg{
				summary: fmt.Sprintf("Created config: %s", p),
				lines:   []string{"Created " + p},
				reload:  true,
			}
		})
	case "add-resource":
		in := AddResourceInput{
			Name:     vals["name"],
			Provider: vals["provider"],
			URL:      vals["url"],
			Token:    vals["token"],
			SSHKey:   vals["ssh_key"],
		}
		return m, m.startJob("Add resource "+in.Name, func(_ context.Context, _ ProgressCallback) jobDoneMsg {
			if err := backend.AddResource(in); err != nil {
				return jobDoneMsg{err: err}
			}
			return jobDoneMsg{summary: fmt.Sprintf("Added resource %s", in.Name), reload: true}
		})
	case "add-group":
		in := AddGroupInput{
			Name:      vals["name"],
			Resource:  vals["resource"],
			Path:      vals["path"],
			LocalPath: vals["local_path"],
			Recursive: f.boolValue("recursive"),
		}
		return m, m.startJob("Add group "+in.Name, func(_ context.Context, _ ProgressCallback) jobDoneMsg {
			if err := backend.AddGroup(in); err != nil {
				return jobDoneMsg{err: err}
			}
			return jobDoneMsg{summary: fmt.Sprintf("Added group %s", in.Name), reload: true}
		})
	case "add-repo":
		in := AddRepoInput{
			Name:      vals["name"],
			Resource:  vals["resource"],
			URL:       vals["url"],
			LocalPath: vals["local_path"],
		}
		return m, m.startJob("Add repo "+in.Name, func(_ context.Context, _ ProgressCallback) jobDoneMsg {
			if err := backend.AddRepo(in); err != nil {
				return jobDoneMsg{err: err}
			}
			return jobDoneMsg{summary: fmt.Sprintf("Added repo %s", in.Name), reload: true}
		})
	case "create-mr":
		if f.MRDraft == nil {
			return m, nil
		}
		req := CreateMRRequest{
			Draft:     *f.MRDraft,
			Title:     vals["title"],
			Body:      vals["body"],
			Target:    vals["target"],
			DraftMode: f.boolValue("draft"),
			WebMode:   f.boolValue("web"),
			PushFirst: f.boolValue("push_first"),
		}
		return m, m.startJob("Create MR/PR "+req.Draft.RepoName, func(ctx context.Context, _ ProgressCallback) jobDoneMsg {
			res, err := backend.CreateMR(ctx, req)
			if err != nil {
				return jobDoneMsg{err: err}
			}
			return jobDoneMsg{
				summary: fmt.Sprintf("%s ready: %s", res.Label, res.URL),
				lines:   []string{res.Title, res.URL},
				mrRes:   res,
				refresh: req.PushFirst,
			}
		})
	case "create-tag":
		if f.TagPreview == nil {
			return m, nil
		}
		req := CreateTagRequest{
			RepoPath:    f.TagPreview.RepoPath,
			RepoName:    f.TagPreview.RepoName,
			Tag:         vals["tag"],
			Message:     vals["message"],
			PushRemotes: f.boolValue("push"),
		}
		return m, m.startJob("Create tag "+req.Tag, func(ctx context.Context, _ ProgressCallback) jobDoneMsg {
			res, err := backend.CreateTag(ctx, req)
			if err != nil {
				return jobDoneMsg{err: err}
			}
			return jobDoneMsg{
				summary: fmt.Sprintf("Created tag %s", res.Tag),
				lines:   res.Lines,
				tagRes:  res,
			}
		})
	}
	return m, nil
}

func (m Model) handlePipelinesKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	pm := m.pipelines
	if pm == nil {
		m.modal = ModalNone
		return m, nil
	}
	switch msg.String() {
	case "esc", "q", "b":
		pm.Watching = false
		pm.WatchGen++
		m.modal = ModalNone
		return m, nil
	case "j", "down":
		if pm.Cursor < len(pm.Pipelines)-1 {
			pm.Cursor++
		}
		return m, nil
	case "k", "up":
		if pm.Cursor > 0 {
			pm.Cursor--
		}
		return m, nil
	case "r":
		pm.Loading = true
		return m.triggerOpenPipelines(pm.Repo)
	case "w":
		if pm.Watching {
			pm.Watching = false
			pm.WatchGen++
			m.setToast(toastInfo, "Stopped watching pipeline #%d", pm.WatchID)
			return m, nil
		}
		if len(pm.Pipelines) == 0 || pm.Cursor >= len(pm.Pipelines) {
			return m, nil
		}
		selected := pm.Pipelines[pm.Cursor]
		pm.Watching = true
		pm.WatchID = selected.ID
		pm.WatchGen++
		m.setToast(toastInfo, "Watching pipeline #%d (polls every 5s)...", selected.ID)
		return m, schedulePipelineWatchTick(pm.WatchGen)
	}
	return m, nil
}

// --- Command Palette & Confirmed action dispatch ---

func (m Model) executePaletteAction(id string) (tea.Model, tea.Cmd) {
	switch id {
	case "sync":
		return m.triggerSync(m.activeScope())
	case "clone-missing":
		return m.triggerCloneMissingInScope()
	case "pull-safe":
		return m.triggerPull(m.scopedRepos(), false)
	case "pull-force":
		targets := m.actionTargetRepos()
		if len(targets) == 0 {
			m.setToast(toastWarn, "No repository selected.")
			return m, nil
		}
		m.confirm = &ConfirmModal{
			Title:        "Confirm Force Pull",
			Message:      fmt.Sprintf("Run `git pull` on %d repo(s) skipping safety checks?", len(targets)),
			Details:      repoNamesList(targets, 8),
			ConfirmLabel: "Force Pull",
			Action:       "force-pull",
			TargetRepos:  targets,
		}
		m.modal = ModalConfirm
		return m, nil
	case "scan-workspace":
		return m.triggerScan(m.actionTargetRepos(), false)
	case "scan-history":
		return m.triggerScan(m.actionTargetRepos(), true)
	case "safe-push":
		if cur := m.currentRepo(); cur != nil {
			return m.triggerSafePush(*cur, false)
		}
		m.setToast(toastWarn, "No repository selected.")
		return m, nil
	case "create-mr":
		if cur := m.currentRepo(); cur != nil {
			return m.triggerPrepareMR(*cur)
		}
		m.setToast(toastWarn, "No repository selected.")
		return m, nil
	case "pipelines":
		if cur := m.currentRepo(); cur != nil {
			return m.triggerOpenPipelines(*cur)
		}
		m.setToast(toastWarn, "No repository selected.")
		return m, nil
	case "tag-v":
		if cur := m.currentRepo(); cur != nil {
			return m.triggerPreviewTag(*cur, false)
		}
		m.setToast(toastWarn, "No repository selected.")
		return m, nil
	case "tag-t":
		if cur := m.currentRepo(); cur != nil {
			return m.triggerPreviewTag(*cur, true)
		}
		m.setToast(toastWarn, "No repository selected.")
		return m, nil
	case "prune":
		return m.triggerPreviewPrune(m.activeScope(), false)
	case "dedup":
		return m.triggerPreviewDedup(m.activeScope())
	case "init-config":
		m.openInitFormModal()
		return m, nil
	case "add-resource":
		m.openAddResourceFormModal()
		return m, nil
	case "add-group":
		m.openAddGroupFormModal()
		return m, nil
	case "add-repo":
		m.openAddRepoFormModal()
		return m, nil
	case "tab-services":
		m.tab = TabServices
		return m, m.refreshServicesCmd("")
	case "tab-groups":
		m.tab = TabGroups
		return m, nil
	case "tab-activity":
		m.tab = TabActivity
		return m, nil
	case "reload":
		m.setToast(toastInfo, "Reloading workspace...")
		return m, m.loadWorkspaceCmd()
	case "shell-helper":
		lines := append([]string{
			"Add this line to ~/.bashrc or ~/.zshrc to enable `gtui` (cd-on-exit):",
			"",
			`  eval "$(grepom tui --shell)"`,
			"",
			"Generated shell function:",
			"",
		}, strings.Split(ShellHelper(), "\n")...)
		m.openTextModal("Shell Directory Jump Helper", "Press G on any repo in gtui to jump", lines)
		return m, nil
	case "help":
		m.modal = ModalHelp
		m.helpOffset = 0
		return m, nil
	}
	return m, nil
}

func (m Model) executeConfirmedAction(cm *ConfirmModal) (tea.Model, tea.Cmd) {
	switch cm.Action {
	case "force-pull":
		return m.triggerPull(cm.TargetRepos, true)
	case "clone-missing":
		return m.triggerClone(cm.TargetRepos)
	case "force-push":
		if cm.TargetRepo != nil {
			return m.triggerSafePush(*cm.TargetRepo, true)
		}
	case "prune-apply":
		backend := m.backend
		scope := cm.Scope
		force := cm.Force
		return m, m.startJob("Prune excluded repos", func(ctx context.Context, _ ProgressCallback) jobDoneMsg {
			rep, err := backend.ApplyPrune(ctx, scope, force)
			if err != nil {
				return jobDoneMsg{err: err}
			}
			lines := formatPruneLines(rep)
			return jobDoneMsg{
				summary: fmt.Sprintf("Prune complete: %d deleted, %d skipped", rep.Deleted, rep.Skipped),
				lines:   lines,
				reload:  true,
			}
		})
	case "dedup-apply":
		backend := m.backend
		scope := cm.Scope
		return m, m.startJob("Dedup repos", func(ctx context.Context, _ ProgressCallback) jobDoneMsg {
			rep, err := backend.ApplyDedup(ctx, scope)
			if err != nil {
				return jobDoneMsg{err: err}
			}
			lines := formatDedupLines(rep)
			return jobDoneMsg{
				summary: fmt.Sprintf("Dedup complete: %d duplicate(s) removed", rep.Removed),
				lines:   lines,
				reload:  true,
			}
		})
	}
	return m, nil
}

// --- Operation triggers ---

func (m Model) reposForScope(scope ScopeFilter) []RepoItem {
	if m.snap == nil {
		return nil
	}
	var out []RepoItem
	for _, r := range m.snap.Repos {
		if m.repoMatchesScope(r, scope) {
			out = append(out, r)
		}
	}
	return out
}

func (m Model) triggerCloneAction() (tea.Model, tea.Cmd) {
	targets := m.actionTargetRepos()
	var missing []RepoItem
	for _, r := range targets {
		if repoStatusCategory(r) == "not_cloned" {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		return m.triggerClone(missing)
	}
	return m.triggerCloneMissingInScope()
}

func (m Model) triggerCloneMissingInScope() (tea.Model, tea.Cmd) {
	var missing []RepoItem
	for _, r := range m.scopedRepos() {
		if repoStatusCategory(r) == "not_cloned" {
			missing = append(missing, r)
		}
	}
	if len(missing) == 0 {
		m.setToast(toastInfo, "All repositories in scope (%s) are already cloned.", m.activeScope().Label())
		return m, nil
	}
	m.confirm = &ConfirmModal{
		Title:        "Clone Missing Repositories",
		Message:      fmt.Sprintf("Clone %d uncloned repository(ies) in scope %s?", len(missing), m.activeScope().Label()),
		Details:      repoNamesList(missing, 8),
		ConfirmLabel: "Clone",
		Action:       "clone-missing",
		TargetRepos:  missing,
	}
	m.modal = ModalConfirm
	return m, nil
}

func (m Model) triggerClone(targets []RepoItem) (tea.Model, tea.Cmd) {
	if len(targets) == 0 {
		m.setToast(toastWarn, "No repository to clone.")
		return m, nil
	}
	backend := m.backend
	title := fmt.Sprintf("Clone %d repo(s)", len(targets))
	if len(targets) == 1 {
		title = "Clone " + targets[0].Repo.Name
	}
	m.setToast(toastInfo, "%s started...", title)
	return m, m.startJob(title, func(ctx context.Context, progress ProgressCallback) jobDoneMsg {
		res, err := backend.CloneRepos(ctx, targets, DefaultOpConcurrency, progress)
		summary := fmt.Sprintf("Clone: %d succeeded, %d failed, %d skipped", res.Succeeded, res.Failed, res.Skipped)
		return jobDoneMsg{summary: summary, lines: res.Lines, err: err, refresh: true}
	})
}

func (m Model) triggerPull(targets []RepoItem, force bool) (tea.Model, tea.Cmd) {
	if len(targets) == 0 {
		m.setToast(toastWarn, "No repository selected.")
		return m, nil
	}
	backend := m.backend
	prefix := "Pull"
	if force {
		prefix = "Force pull"
	}
	title := fmt.Sprintf("%s %d repo(s)", prefix, len(targets))
	if len(targets) == 1 {
		title = prefix + " " + targets[0].Repo.Name
	}
	m.setToast(toastInfo, "%s started...", title)
	return m, m.startJob(title, func(ctx context.Context, progress ProgressCallback) jobDoneMsg {
		res, err := backend.PullRepos(ctx, targets, force, DefaultOpConcurrency, progress)
		summary := fmt.Sprintf("%s: %d ok, %d failed, %d skipped", prefix, res.Succeeded, res.Failed, res.Skipped)
		return jobDoneMsg{summary: summary, lines: res.Lines, err: err, refresh: true}
	})
}

func (m Model) triggerSync(scope ScopeFilter) (tea.Model, tea.Cmd) {
	backend := m.backend
	title := "Sync " + scope.Label()
	m.setToast(toastInfo, "Syncing %s...", scope.Label())
	return m, m.startJob(title, func(ctx context.Context, progress ProgressCallback) jobDoneMsg {
		res, err := backend.SyncGroups(ctx, scope, progress)
		summary := fmt.Sprintf("Sync (%s): %d discovered, %d new, %d failed", scope.Label(), res.Discovered, res.NewAdded, res.Failed)
		return jobDoneMsg{summary: summary, lines: res.Lines, err: err, reload: true}
	})
}

func (m Model) triggerScan(targets []RepoItem, history bool) (tea.Model, tea.Cmd) {
	if len(targets) == 0 {
		m.setToast(toastWarn, "No cloned repository selected to scan.")
		return m, nil
	}
	backend := m.backend
	mode := "workspace"
	if history {
		mode = "history"
	}
	title := fmt.Sprintf("Scan %d repo(s) (%s)", len(targets), mode)
	if len(targets) == 1 {
		title = fmt.Sprintf("Scan %s (%s)", targets[0].Repo.Name, mode)
	}
	m.setToast(toastInfo, "%s started...", title)
	return m, m.startJob(title, func(ctx context.Context, progress ProgressCallback) jobDoneMsg {
		sum, err := backend.ScanRepos(ctx, targets, history, false, progress)
		if err != nil {
			return jobDoneMsg{err: err}
		}
		summary := fmt.Sprintf("Scan (%s): %d finding(s), %d ignored across %d repo(s)", mode, len(sum.Findings), sum.IgnoredCount, sum.ScannedRepos)
		return jobDoneMsg{summary: summary, lines: formatScanLines(sum), scan: sum}
	})
}

func (m Model) triggerSafePush(repoItem RepoItem, forceSecrets bool) (tea.Model, tea.Cmd) {
	backend := m.backend
	title := "Safe push " + repoItem.Repo.Name
	if forceSecrets {
		title = "Force push " + repoItem.Repo.Name
	}
	m.setToast(toastInfo, "%s...", title)
	itemCopy := repoItem
	return m, m.startJob(title, func(ctx context.Context, _ ProgressCallback) jobDoneMsg {
		res, err := backend.SafePush(ctx, itemCopy, forceSecrets)
		if err != nil {
			var lines []string
			if res != nil && res.Output != "" {
				lines = strings.Split(res.Output, "\n")
			}
			return jobDoneMsg{err: err, lines: lines}
		}
		lines := []string{res.Output}
		if res.BlockedBySecrets {
			lines = formatScanLines(res.Scan)
		}
		return jobDoneMsg{
			summary:  fmt.Sprintf("Push %s (blocked=%v)", itemCopy.Repo.Name, res.BlockedBySecrets),
			lines:    lines,
			push:     res,
			pushRepo: &itemCopy,
			refresh:  !res.BlockedBySecrets,
		}
	})
}

func (m Model) triggerPrepareMR(repoItem RepoItem) (tea.Model, tea.Cmd) {
	backend := m.backend
	m.setToast(toastInfo, "Inspecting %s for MR/PR...", repoItem.Repo.Name)
	return m, m.startJob("Prepare MR/PR "+repoItem.Repo.Name, func(ctx context.Context, _ ProgressCallback) jobDoneMsg {
		draft, err := backend.PrepareMR(ctx, repoItem)
		if err != nil {
			return jobDoneMsg{err: err}
		}
		return jobDoneMsg{summary: "Prepared MR/PR draft for " + repoItem.Repo.Name, mrDraft: draft}
	})
}

func (m Model) triggerOpenPipelines(repoItem RepoItem) (tea.Model, tea.Cmd) {
	backend := m.backend
	itemCopy := repoItem
	m.pipelines = &PipelinesModal{Repo: itemCopy, Loading: true}
	m.modal = ModalPipelines
	return m, m.startJob("Pipelines "+itemCopy.Repo.Name, func(ctx context.Context, _ ProgressCallback) jobDoneMsg {
		pipes, err := backend.ListPipelines(ctx, itemCopy, 10)
		return jobDoneMsg{
			summary:   fmt.Sprintf("Loaded %d pipeline(s) for %s", len(pipes), itemCopy.Repo.Name),
			err:       err,
			pipelines: pipes,
			pipeRepo:  &itemCopy,
		}
	})
}

func (m Model) triggerPreviewTag(repoItem RepoItem, testVersion bool) (tea.Model, tea.Cmd) {
	backend := m.backend
	m.setToast(toastInfo, "Calculating next tag for %s...", repoItem.Repo.Name)
	return m, m.startJob("Preview tag "+repoItem.Repo.Name, func(ctx context.Context, _ ProgressCallback) jobDoneMsg {
		prev, err := backend.PreviewTag(ctx, repoItem, testVersion)
		if err != nil {
			return jobDoneMsg{err: err}
		}
		return jobDoneMsg{summary: fmt.Sprintf("Next tag for %s: %s", repoItem.Repo.Name, prev.NextTag), tagPrev: prev}
	})
}

func (m Model) triggerPreviewPrune(scope ScopeFilter, force bool) (tea.Model, tea.Cmd) {
	backend := m.backend
	m.setToast(toastInfo, "Running prune dry-run...")
	return m, m.startJob("Prune preview", func(ctx context.Context, _ ProgressCallback) jobDoneMsg {
		rep, err := backend.PreviewPrune(ctx, scope, force)
		if err != nil {
			return jobDoneMsg{err: err}
		}
		return jobDoneMsg{
			summary:    fmt.Sprintf("Prune preview: %d deletable, %d skipped", rep.Deleted, rep.Skipped),
			lines:      formatPruneLines(rep),
			prunePrev:  rep,
			pruneScope: scope,
			pruneForce: force,
		}
	})
}

func (m Model) triggerPreviewDedup(scope ScopeFilter) (tea.Model, tea.Cmd) {
	backend := m.backend
	m.setToast(toastInfo, "Running dedup dry-run...")
	return m, m.startJob("Dedup preview", func(ctx context.Context, _ ProgressCallback) jobDoneMsg {
		rep, err := backend.PreviewDedup(ctx, scope)
		if err != nil {
			return jobDoneMsg{err: err}
		}
		return jobDoneMsg{
			summary:    fmt.Sprintf("Dedup preview: %d intra-group, %d cross-group", len(rep.IntraDups), len(rep.CrossDups)),
			lines:      formatDedupLines(rep),
			dedupPrev:  rep,
			dedupScope: scope,
		}
	})
}

func (m Model) refreshServicesCmd(toast string) tea.Cmd {
	backend := m.backend
	return func() tea.Msg {
		list, err := backend.ListServices()
		return servicesRefreshedMsg{services: list, err: err, toast: toast}
	}
}

func scheduleServiceLogTick(path string) tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg {
		return serviceLogTickMsg{path: path}
	})
}

func schedulePipelineWatchTick(gen int) tea.Cmd {
	return tea.Tick(5*time.Second, func(time.Time) tea.Msg {
		return pipelineWatchTickMsg{gen: gen}
	})
}

// --- Modal builders ---

func (m *Model) openTextModal(title, subtitle string, lines []string) {
	m.textView = scrollText{
		Title:    title,
		Subtitle: subtitle,
		Lines:    lines,
		Offset:   0,
	}
	m.modal = ModalText
}

func (m *Model) openScanResultModal(sum *ScanSummary) {
	mode := "Workspace"
	if sum.History {
		mode = "Git History"
	}
	sub := fmt.Sprintf("Mode: %s  |  Repos: %d  |  Findings: %d  |  Ignored: %d", mode, sum.ScannedRepos, len(sum.Findings), sum.IgnoredCount)
	m.openTextModal("Secret Scan Results", sub, formatScanLines(sum))
}

func (m *Model) openInitFormModal() {
	m.form = &modalForm{
		Kind:        "init",
		Title:       "Initialize .grepom.yml",
		Description: "Creates a new grepom configuration file.",
		SubmitLabel: "Create Config",
		Fields: []formField{
			{Key: "path", Label: "Config path", Kind: fieldText, Input: newTextInput(".grepom.yml", ".grepom.yml"), Required: true},
			{Key: "base", Label: "Base directory", Kind: fieldText, Input: newTextInput("~/projects", "~/projects"), Required: true},
		},
	}
	m.modal = ModalForm
}

func (m *Model) openAddResourceFormModal() {
	m.form = &modalForm{
		Kind:        "add-resource",
		Title:       "Add Remote Resource",
		Description: "Supports ${ENV_VAR} token placeholders.",
		SubmitLabel: "Add Resource",
		Fields: []formField{
			{Key: "name", Label: "Name", Kind: fieldText, Input: newTextInput("", "e.g. my-github"), Required: true},
			{Key: "provider", Label: "Provider", Kind: fieldSelect, Options: []string{"github", "gitlab", "codeup", "generic"}, Required: true},
			{Key: "url", Label: "Host / URL", Kind: fieldText, Input: newTextInput("github.com", "github.com or gitlab.example.com"), Required: true},
			{Key: "token", Label: "Token / ${ENV}", Kind: fieldText, Input: newTextInput("${GITHUB_TOKEN}", "${GITHUB_TOKEN}")},
			{Key: "ssh_key", Label: "SSH key (opt)", Kind: fieldText, Input: newTextInput("", "~/.ssh/id_ed25519")},
		},
	}
	m.modal = ModalForm
}

func (m *Model) openAddGroupFormModal() {
	var resOpts []string
	if m.snap != nil {
		resOpts = append(resOpts, m.snap.ResourceNames...)
	}
	resField := formField{Key: "resource", Label: "Resource", Kind: fieldText, Input: newTextInput("", "resource name")}
	if len(resOpts) > 0 {
		resField = formField{Key: "resource", Label: "Resource", Kind: fieldSelect, Options: resOpts}
	}
	m.form = &modalForm{
		Kind:        "add-group",
		Title:       "Add Remote Group",
		Description: "Add a GitLab group or GitHub org to .grepom.yml.",
		SubmitLabel: "Add Group",
		Fields: []formField{
			{Key: "name", Label: "Group name", Kind: fieldText, Input: newTextInput("", "e.g. frontend"), Required: true},
			resField,
			{Key: "path", Label: "Remote path", Kind: fieldText, Input: newTextInput("", "my-org/frontend")},
			{Key: "local_path", Label: "Local path", Kind: fieldText, Input: newTextInput("", "./frontend")},
			{Key: "recursive", Label: "Recursive", Kind: fieldBool, BoolVal: false},
		},
	}
	m.modal = ModalForm
}

func (m *Model) openAddRepoFormModal() {
	var resOpts []string
	if m.snap != nil {
		resOpts = append([]string{""}, m.snap.ResourceNames...)
	}
	resField := formField{Key: "resource", Label: "Resource (opt)", Kind: fieldText, Input: newTextInput("", "optional")}
	if len(resOpts) > 1 {
		resField = formField{Key: "resource", Label: "Resource (opt)", Kind: fieldSelect, Options: resOpts}
	}
	m.form = &modalForm{
		Kind:        "add-repo",
		Title:       "Add Standalone Repo",
		Description: "Add an independent git repository to .grepom.yml.",
		SubmitLabel: "Add Repo",
		Fields: []formField{
			{Key: "name", Label: "Repo name", Kind: fieldText, Input: newTextInput("", "e.g. dotfiles"), Required: true},
			resField,
			{Key: "url", Label: "Clone URL", Kind: fieldText, Input: newTextInput("", "https://github.com/org/repo.git"), Required: true},
			{Key: "local_path", Label: "Local path", Kind: fieldText, Input: newTextInput("", "./dotfiles")},
		},
	}
	m.modal = ModalForm
}

func (m *Model) openMRFormModal(d *MRDraft) {
	desc := fmt.Sprintf("Repo: %s (%s)  |  Source: %s", d.RepoName, d.ProviderName, d.SourceBranch)
	if d.HasUnpushed {
		desc += fmt.Sprintf("  |  %d unpushed commit(s)", d.UnpushedCount)
	}
	if d.ErrorHint != "" {
		desc += "\n" + d.ErrorHint
	}
	m.form = &modalForm{
		Kind:        "create-mr",
		Title:       fmt.Sprintf("Create %s (%s)", strings.ToUpper(d.ProviderName), d.RepoName),
		Description: desc,
		SubmitLabel: "Create",
		MRDraft:     d,
		Fields: []formField{
			{Key: "target", Label: "Target branch", Kind: fieldText, Input: newTextInput(d.TargetBranch, "main"), Required: true},
			{Key: "title", Label: "Title", Kind: fieldText, Input: newTextInput(d.Title, "PR/MR title"), Required: true},
			{Key: "body", Label: "Description", Kind: fieldText, Input: newTextInput(d.Body, "optional summary")},
			{Key: "draft", Label: "Draft", Kind: fieldBool, BoolVal: false},
			{Key: "web", Label: "Open in browser", Kind: fieldBool, BoolVal: false},
			{Key: "push_first", Label: "Push branch first", Kind: fieldBool, BoolVal: d.HasUnpushed},
		},
	}
	m.modal = ModalForm
}

func (m *Model) openTagFormModal(p *TagPreview) {
	latest := p.LatestVTag
	if latest == "" {
		latest = "(none)"
	}
	desc := fmt.Sprintf("Repo: %s  |  Latest v-tag: %s  |  Suggested: %s", p.RepoName, latest, p.NextTag)
	if p.FetchWarn != "" {
		desc += "\n" + p.FetchWarn
	}
	m.form = &modalForm{
		Kind:        "create-tag",
		Title:       "Create Version Tag",
		Description: desc,
		SubmitLabel: "Create Tag",
		TagPreview:  p,
		Fields: []formField{
			{Key: "tag", Label: "Tag name", Kind: fieldText, Input: newTextInput(p.NextTag, "v0.1.0"), Required: true},
			{Key: "message", Label: "Annotation (opt)", Kind: fieldText, Input: newTextInput("", "leave empty for lightweight tag")},
			{Key: "push", Label: "Push to remotes", Kind: fieldBool, BoolVal: false},
		},
	}
	m.modal = ModalForm
}

func (m *Model) openPruneConfirmModal(rep *PruneReport, scope ScopeFilter, force bool) {
	lines := formatPruneLines(rep)
	if rep.Deleted == 0 {
		m.openTextModal("Prune Preview (No Deletable Repos)", fmt.Sprintf("Scope: %s", scope.Label()), lines)
		return
	}
	m.confirm = &ConfirmModal{
		Title:        "Confirm Prune Excluded Repos",
		Message:      fmt.Sprintf("Delete %d excluded cloned repository(ies) from disk? (%d skipped)", rep.Deleted, rep.Skipped),
		Details:      lines,
		ConfirmLabel: "Delete",
		Action:       "prune-apply",
		Scope:        scope,
		Force:        force,
	}
	m.modal = ModalConfirm
}

func (m *Model) openDedupConfirmModal(rep *DedupReport, scope ScopeFilter) {
	lines := formatDedupLines(rep)
	if len(rep.IntraDups) == 0 {
		m.openTextModal("Dedup Preview", fmt.Sprintf("Scope: %s (no intra-group duplicates to remove)", scope.Label()), lines)
		return
	}
	m.confirm = &ConfirmModal{
		Title:        "Confirm Deduplicate Config",
		Message:      fmt.Sprintf("Remove %d intra-group duplicate entry(ies) from .grepom.yml?", len(rep.IntraDups)),
		Details:      lines,
		ConfirmLabel: "Apply Dedup",
		Action:       "dedup-apply",
		Scope:        scope,
	}
	m.modal = ModalConfirm
}

// --- Formatting helpers ---

func formatRepoDetailLines(item RepoItem) []string {
	lines := []string{
		fmt.Sprintf("Name:      %s", item.Repo.Name),
		fmt.Sprintf("Path:      %s", item.FullPath),
		fmt.Sprintf("Group:     %s", emptyDash(item.Repo.GroupName)),
		fmt.Sprintf("Resource:  %s", emptyDash(item.Repo.Resource)),
		fmt.Sprintf("Provider:  %s", emptyDash(item.Repo.Provider)),
		fmt.Sprintf("SSH URL:   %s", emptyDash(item.Repo.SSHURL)),
		fmt.Sprintf("HTTPS URL: %s", emptyDash(item.Repo.CloneURL)),
	}
	if item.StatusReady && item.Status != nil {
		st := item.Status
		lines = append(lines,
			"",
			fmt.Sprintf("Cloned:    %v", st.Cloned && !st.NotARepo),
			fmt.Sprintf("Branch:    %s", emptyDash(st.Branch)),
			fmt.Sprintf("Dirty:     %d file(s)", st.Dirty),
			fmt.Sprintf("Ahead:     %d commit(s)", st.Ahead),
			fmt.Sprintf("Behind:    %d commit(s)", st.Behind),
		)
	}
	return lines
}

func formatScanLines(sum *ScanSummary) []string {
	if sum == nil {
		return []string{"No scan results."}
	}
	var lines []string
	if sum.GitleaksConfig != "" {
		lines = append(lines, "Gitleaks config: "+sum.GitleaksConfig, "")
	}
	if len(sum.Findings) == 0 {
		lines = append(lines, "No secrets found.")
	} else {
		for _, f := range sum.Findings {
			lines = append(lines, fmt.Sprintf("[%s] %s  %s:%d  (%s)  %s",
				strings.ToUpper(string(f.Severity)), f.Repo, f.File, f.Line, f.RuleID, f.Masked))
		}
	}
	if sum.IgnoredCount > 0 {
		lines = append(lines, "", fmt.Sprintf("Ignored %d obviously-fake value(s): %s", sum.IgnoredCount, sum.IgnoredSummary))
	}
	for _, e := range sum.Errors {
		lines = append(lines, "error: "+e)
	}
	return lines
}

func formatPruneLines(rep *PruneReport) []string {
	if rep == nil || len(rep.Entries) == 0 {
		return []string{"No excluded repositories found to prune."}
	}
	var lines []string
	for _, e := range rep.Entries {
		switch e.Category {
		case "safe_delete":
			verb := "will delete"
			if rep.Applied {
				verb = "deleted"
			}
			lines = append(lines, fmt.Sprintf("  %s: %s (%s)", verb, e.Name, e.Reason))
		case "unsafe_delete":
			lines = append(lines, fmt.Sprintf("  skipped: %s (%s)", e.Name, e.Reason))
		case "not_cloned":
			lines = append(lines, fmt.Sprintf("  not cloned: %s", e.Name))
		}
	}
	for _, errStr := range rep.Errors {
		lines = append(lines, "  error: "+errStr)
	}
	return lines
}

func formatDedupLines(rep *DedupReport) []string {
	if rep == nil || (len(rep.IntraDups) == 0 && len(rep.CrossDups) == 0) {
		return []string{"No duplicates found."}
	}
	var lines []string
	if len(rep.IntraDups) > 0 {
		lines = append(lines, "Intra-group duplicates:")
		for _, d := range rep.IntraDups {
			lines = append(lines, fmt.Sprintf("  %s: %s (%s)", d.Group, d.Name, d.URL))
		}
	}
	if len(rep.CrossDups) > 0 {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, "Cross-group URL warnings:")
		for _, c := range rep.CrossDups {
			lines = append(lines, fmt.Sprintf("  %s -> [%s]", c.URL, strings.Join(c.Groups, ", ")))
		}
	}
	for _, errStr := range rep.Errors {
		lines = append(lines, "error: "+errStr)
	}
	return lines
}

func repoNamesList(items []RepoItem, limit int) []string {
	if len(items) == 0 {
		return nil
	}
	var lines []string
	for i, item := range items {
		if i >= limit {
			lines = append(lines, fmt.Sprintf("  ...and %d more", len(items)-limit))
			break
		}
		lines = append(lines, "  - "+item.Repo.Name)
	}
	return lines
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
