package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/wii/grepom/cicd"
)

// Tab identifies one of the 4 top-level workbench views.
type Tab int

const (
	TabRepos Tab = iota
	TabGroups
	TabServices
	TabActivity
)

func (t Tab) Title() string {
	switch t {
	case TabRepos:
		return "Repos"
	case TabGroups:
		return "Groups"
	case TabServices:
		return "Services"
	case TabActivity:
		return "Activity"
	default:
		return "Repos"
	}
}

// StatusFilter filters the Repos tab by git working-tree status.
type StatusFilter int

const (
	FilterAll StatusFilter = iota
	FilterAttention
	FilterDirty
	FilterAhead
	FilterBehind
	FilterNotCloned
	FilterClean
)

func (f StatusFilter) Label() string {
	switch f {
	case FilterAttention:
		return "Attention"
	case FilterDirty:
		return "Dirty"
	case FilterAhead:
		return "Ahead"
	case FilterBehind:
		return "Behind"
	case FilterNotCloned:
		return "Not Cloned"
	case FilterClean:
		return "Clean"
	default:
		return "All"
	}
}

func (f StatusFilter) Next() StatusFilter {
	return (f + 1) % (FilterClean + 1)
}

// ModalKind tracks the active overlay modal (mutually exclusive).
type ModalKind int

const (
	ModalNone ModalKind = iota
	ModalHelp
	ModalPalette
	ModalConfirm
	ModalForm
	ModalText
	ModalPipelines
)

type toastKind int

const (
	toastInfo toastKind = iota
	toastSuccess
	toastWarn
	toastError
)

type toastMessage struct {
	Kind toastKind
	Text string
}

// ActivityRecord tracks one background task executed during the TUI session.
type ActivityRecord struct {
	ID        int
	Title     string
	Status    string // "running", "done", "error", "canceled"
	Done      int
	Total     int
	Current   string
	Summary   string
	Lines     []string
	StartedAt time.Time
	EndedAt   time.Time
	cancel    context.CancelFunc
}

// PaletteAction represents one searchable entry in the Command Palette.
type PaletteAction struct {
	ID          string
	Title       string
	CLIHint     string
	Keywords    string
	Description string
}

// ConfirmModal holds state for a destructive/remote action confirmation prompt.
type ConfirmModal struct {
	Title        string
	Message      string
	Details      []string
	ConfirmLabel string
	Action       string // "force-pull", "clone-missing", "force-push", "prune-apply", "dedup-apply"
	// Payloads for the confirmed action
	TargetRepos []RepoItem
	TargetRepo  *RepoItem
	Scope       ScopeFilter
	Force       bool
}

// PipelinesModal holds CI/CD pipeline listing and live-watch state.
type PipelinesModal struct {
	Repo        RepoItem
	Pipelines   []cicd.Pipeline
	Cursor      int
	Loading     bool
	Watching    bool
	WatchID     int
	WatchGen    int
	ErrMsg      string
	LastUpdated time.Time
}

// RepoCounts summarizes repository states across the current scope.
type RepoCounts struct {
	Total     int
	Attention int
	Dirty     int
	Ahead     int
	Behind    int
	NotCloned int
	Clean     int
	Checking  int
}

// Model is the root Bubble Tea state machine for the grepom TUI workbench.
type Model struct {
	ctx     context.Context
	backend Backend
	opts    Options

	width  int
	height int

	tab      Tab
	quitting bool
	jumpDir  string

	// Workspace state
	loadingWorkspace bool
	loadErr          string
	snap             *WorkspaceSnapshot

	// Repos view state
	scopeList     []ScopeFilter
	scopeIdx      int
	statusFilter  StatusFilter
	searchInput   textInput
	searching     bool
	repoCursor    int
	repoOffset    int
	selected      map[string]bool // keyed by FullPath
	showDetail    bool            // toggles inline detail drawer on narrow screens
	refreshGen    int
	refreshing    bool
	refreshDone   int
	refreshTotal  int
	refreshCancel context.CancelFunc

	// Groups view state
	groupCursor int
	groupOffset int

	// Services view state
	svcCursor int
	svcOffset int

	// Activity view state
	activities     []*ActivityRecord
	nextJobID      int
	activityCursor int
	activityOffset int

	// Overlays
	modal        ModalKind
	paletteInput textInput
	paletteItems []PaletteAction
	paletteCur   int
	confirm      *ConfirmModal
	form         *modalForm
	textView     scrollText
	pipelines    *PipelinesModal
	helpOffset   int

	toast toastMessage
}

// NewModel builds an initialized TUI Model ready for Bubble Tea or direct unit tests.
func NewModel(ctx context.Context, backend Backend, opts Options) Model {
	if ctx == nil {
		ctx = context.Background()
	}
	return Model{
		ctx:              ctx,
		backend:          backend,
		opts:             opts,
		width:            120,
		height:           32,
		tab:              opts.InitialTab,
		loadingWorkspace: true,
		searchInput:      newTextInput("", "Filter repos by name, group, or path..."),
		paletteInput:     newTextInput("", "Type an action or CLI command..."),
		selected:         make(map[string]bool),
		paletteItems:     defaultPaletteActions(),
	}
}

// SelectedJumpDir returns the repository path selected for directory jumping (--print-dir).
func (m Model) SelectedJumpDir() string {
	return m.jumpDir
}

func (m *Model) cancelAll() {
	if m.refreshCancel != nil {
		m.refreshCancel()
		m.refreshCancel = nil
	}
	for _, a := range m.activities {
		if a.Status == "running" && a.cancel != nil {
			a.cancel()
			a.Status = "canceled"
		}
	}
}

func (m *Model) setToast(kind toastKind, format string, args ...any) {
	m.toast = toastMessage{
		Kind: kind,
		Text: fmt.Sprintf(format, args...),
	}
}

func (m Model) activeScope() ScopeFilter {
	if len(m.scopeList) == 0 || m.scopeIdx < 0 || m.scopeIdx >= len(m.scopeList) {
		return ScopeFilter{}
	}
	return m.scopeList[m.scopeIdx]
}

func (m *Model) rebuildScopes() {
	prev := m.activeScope()
	scopes := []ScopeFilter{{}}
	if m.snap != nil {
		for _, v := range m.snap.VGroupNames {
			scopes = append(scopes, ScopeFilter{Kind: "vgroup", Name: v})
		}
		for _, g := range m.snap.GroupNames {
			scopes = append(scopes, ScopeFilter{Kind: "group", Name: g})
		}
		for _, r := range m.snap.ResourceNames {
			scopes = append(scopes, ScopeFilter{Kind: "resource", Name: r})
		}
	}
	m.scopeList = scopes
	m.scopeIdx = 0
	for i, s := range scopes {
		if s == prev {
			m.scopeIdx = i
			break
		}
	}
}

func (m *Model) setScope(target ScopeFilter) {
	for i, s := range m.scopeList {
		if s == target {
			m.scopeIdx = i
			m.repoCursor = 0
			m.repoOffset = 0
			return
		}
	}
	m.scopeIdx = 0
}

// repoMatchesScope checks whether item belongs to the active scope filter.
func (m Model) repoMatchesScope(item RepoItem, scope ScopeFilter) bool {
	if scope.Kind == "" || scope.Name == "" {
		return true
	}
	switch scope.Kind {
	case "group":
		return item.Repo.GroupName == scope.Name
	case "resource":
		return item.Repo.Resource == scope.Name
	case "vgroup":
		if m.snap == nil || m.snap.Config == nil {
			return false
		}
		vg, ok := m.snap.Config.VirtualGroups[scope.Name]
		if !ok {
			return false
		}
		for _, gn := range vg.Groups {
			if item.Repo.GroupName == gn {
				return true
			}
		}
		if item.Repo.GroupName == "" {
			for _, rn := range vg.Repos {
				if item.Repo.Name == rn {
					return true
				}
			}
		}
		return false
	default:
		return true
	}
}

func repoStatusCategory(item RepoItem) string {
	if !item.StatusReady || item.Status == nil {
		return "checking"
	}
	st := item.Status
	switch {
	case !st.Cloned || st.NotARepo:
		return "not_cloned"
	case !st.Clean:
		return "dirty"
	case st.Ahead > 0:
		return "ahead"
	case st.Behind > 0:
		return "behind"
	default:
		return "clean"
	}
}

func repoMatchesStatusFilter(item RepoItem, filter StatusFilter) bool {
	if filter == FilterAll {
		return true
	}
	cat := repoStatusCategory(item)
	switch filter {
	case FilterAttention:
		return cat == "dirty" || cat == "ahead"
	case FilterDirty:
		return cat == "dirty"
	case FilterAhead:
		return cat == "ahead"
	case FilterBehind:
		return cat == "behind"
	case FilterNotCloned:
		return cat == "not_cloned"
	case FilterClean:
		return cat == "clean"
	default:
		return true
	}
}

// scopedRepos returns all repos matching the active scope (ignoring status/search).
func (m Model) scopedRepos() []RepoItem {
	if m.snap == nil {
		return nil
	}
	scope := m.activeScope()
	var out []RepoItem
	for _, r := range m.snap.Repos {
		if m.repoMatchesScope(r, scope) {
			out = append(out, r)
		}
	}
	return out
}

// repoCounts computes summary counts for repos in the current scope.
func (m Model) repoCounts() RepoCounts {
	var c RepoCounts
	for _, r := range m.scopedRepos() {
		c.Total++
		switch repoStatusCategory(r) {
		case "checking":
			c.Checking++
		case "not_cloned":
			c.NotCloned++
		case "dirty":
			c.Dirty++
			c.Attention++
		case "ahead":
			c.Ahead++
			c.Attention++
		case "behind":
			c.Behind++
		case "clean":
			c.Clean++
		}
	}
	return c
}

// visibleRepos returns repositories matching scope, status filter, and search query.
func (m Model) visibleRepos() []RepoItem {
	scoped := m.scopedRepos()
	query := strings.ToLower(strings.TrimSpace(m.searchInput.Value))
	var out []RepoItem
	for _, item := range scoped {
		if !repoMatchesStatusFilter(item, m.statusFilter) {
			continue
		}
		if query != "" {
			hay := strings.ToLower(item.Repo.Name + " " + item.Repo.GroupName + " " + item.Repo.Resource + " " + item.FullPath)
			if !strings.Contains(hay, query) {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func (m *Model) clampCursors() {
	repos := m.visibleRepos()
	if len(repos) == 0 {
		m.repoCursor = 0
		m.repoOffset = 0
	} else if m.repoCursor >= len(repos) {
		m.repoCursor = len(repos) - 1
	} else if m.repoCursor < 0 {
		m.repoCursor = 0
	}

	groupCount := 0
	svcCount := 0
	if m.snap != nil {
		groupCount = len(m.snap.Groups)
		svcCount = len(m.snap.Services)
	}
	if groupCount == 0 {
		m.groupCursor = 0
		m.groupOffset = 0
	} else if m.groupCursor >= groupCount {
		m.groupCursor = groupCount - 1
	}

	if svcCount == 0 {
		m.svcCursor = 0
		m.svcOffset = 0
	} else if m.svcCursor >= svcCount {
		m.svcCursor = svcCount - 1
	}

	if len(m.activities) == 0 {
		m.activityCursor = 0
		m.activityOffset = 0
	} else if m.activityCursor >= len(m.activities) {
		m.activityCursor = len(m.activities) - 1
	}
}

func (m Model) currentRepo() *RepoItem {
	repos := m.visibleRepos()
	if len(repos) == 0 || m.repoCursor < 0 || m.repoCursor >= len(repos) {
		return nil
	}
	item := repos[m.repoCursor]
	return &item
}

// actionTargetRepos returns checked repos (if any) or the highlighted repo.
func (m Model) actionTargetRepos() []RepoItem {
	visible := m.visibleRepos()
	var checked []RepoItem
	for _, item := range visible {
		if m.selected[item.FullPath] {
			checked = append(checked, item)
		}
	}
	if len(checked) > 0 {
		return checked
	}
	if cur := m.currentRepo(); cur != nil {
		return []RepoItem{*cur}
	}
	return nil
}

func (m Model) currentGroup() *GroupItem {
	if m.snap == nil || len(m.snap.Groups) == 0 || m.groupCursor < 0 || m.groupCursor >= len(m.snap.Groups) {
		return nil
	}
	g := m.snap.Groups[m.groupCursor]
	return &g
}

func (m Model) currentService() *ServiceItem {
	if m.snap == nil || len(m.snap.Services) == 0 || m.svcCursor < 0 || m.svcCursor >= len(m.snap.Services) {
		return nil
	}
	s := m.snap.Services[m.svcCursor]
	return &s
}

func (m Model) runningActivitiesCount() int {
	n := 0
	for _, a := range m.activities {
		if a.Status == "running" {
			n++
		}
	}
	return n
}

func (m Model) latestRunningActivity() *ActivityRecord {
	for _, a := range m.activities {
		if a.Status == "running" {
			return a
		}
	}
	return nil
}

func (m Model) filteredPaletteActions() []PaletteAction {
	query := strings.ToLower(strings.TrimSpace(m.paletteInput.Value))
	if query == "" {
		return m.paletteItems
	}
	var out []PaletteAction
	for _, item := range m.paletteItems {
		hay := strings.ToLower(item.Title + " " + item.CLIHint + " " + item.Keywords + " " + item.Description)
		if strings.Contains(hay, query) {
			out = append(out, item)
		}
	}
	return out
}

func defaultPaletteActions() []PaletteAction {
	return []PaletteAction{
		{ID: "sync", Title: "Sync remote repositories", CLIHint: "grepom sync", Keywords: "discover metadata", Description: "Fetch repo metadata from configured groups"},
		{ID: "clone-missing", Title: "Clone missing repositories", CLIHint: "grepom clone", Keywords: "download checkout", Description: "Clone uncloned repos in current scope"},
		{ID: "pull-safe", Title: "Safe pull repositories", CLIHint: "grepom pull", Keywords: "update git", Description: "Pull clean repos on their default branch"},
		{ID: "pull-force", Title: "Force pull repositories", CLIHint: "grepom pull --force", Keywords: "update force", Description: "Pull selected repos skipping safety checks (confirms first)"},
		{ID: "scan-workspace", Title: "Scan for secrets (workspace)", CLIHint: "grepom scan", Keywords: "gitleaks security", Description: "Scan workspace files using workspace gitleaks rules"},
		{ID: "scan-history", Title: "Scan for secrets (git history)", CLIHint: "grepom scan --history", Keywords: "gitleaks security commits", Description: "Scan full git history of target repo(s)"},
		{ID: "safe-push", Title: "Safe push selected repo", CLIHint: "grepom push", Keywords: "git upload secret guard", Description: "Scan selected repo for secrets before running git push"},
		{ID: "create-mr", Title: "Create Merge / Pull Request", CLIHint: "grepom mr / pr", Keywords: "pull request gitlab github codeup", Description: "Auto-detect branch and open MR/PR creation form"},
		{ID: "pipelines", Title: "View / Watch CI pipelines", CLIHint: "grepom watch / pipeline", Keywords: "ci cd build actions", Description: "List and live-watch CI/CD pipelines for selected repo"},
		{ID: "tag-v", Title: "Create release tag (vX.Y.Z)", CLIHint: "grepom tag", Keywords: "version release", Description: "Preview next v-version tag and create/push"},
		{ID: "tag-t", Title: "Create test tag (tX.Y.Z.N)", CLIHint: "grepom tag -t", Keywords: "version test release", Description: "Preview next t-version tag and create/push"},
		{ID: "prune", Title: "Prune excluded repos (preview -> apply)", CLIHint: "grepom prune", Keywords: "clean remove delete", Description: "Dry-run excluded cloned repos before confirming removal"},
		{ID: "dedup", Title: "Deduplicate repos (preview -> apply)", CLIHint: "grepom dedup", Keywords: "duplicate config clean", Description: "Detect intra-group and cross-group duplicates"},
		{ID: "init-config", Title: "Initialize .grepom.yml config", CLIHint: "grepom init", Keywords: "setup create workspace", Description: "Create a new .grepom.yml configuration file"},
		{ID: "add-resource", Title: "Add remote resource", CLIHint: "grepom add resource", Keywords: "gitlab github codeup auth", Description: "Add an authentication provider resource to config"},
		{ID: "add-group", Title: "Add remote group", CLIHint: "grepom add group", Keywords: "org team", Description: "Add a GitLab group or GitHub organization to config"},
		{ID: "add-repo", Title: "Add standalone repository", CLIHint: "grepom add repo", Keywords: "single url", Description: "Add a standalone repo entry to config"},
		{ID: "tab-services", Title: "Manage local services", CLIHint: "grepom svc", Keywords: "process logs restart", Description: "Switch to Services tab to start/stop/tail local processes"},
		{ID: "tab-groups", Title: "Browse groups & resources", CLIHint: "grepom list groups", Keywords: "vgroup filter", Description: "Switch to Groups tab to inspect and filter scopes"},
		{ID: "tab-activity", Title: "Inspect activity & task logs", CLIHint: "logs tasks", Keywords: "output history progress", Description: "Switch to Activity tab to view background job output"},
		{ID: "reload", Title: "Reload config & refresh statuses", CLIHint: "refresh", Keywords: "status reload", Description: "Re-read .grepom.yml and refresh git status for all repos"},
		{ID: "shell-helper", Title: "Show gtui() directory jump helper", CLIHint: "grepom tui --shell", Keywords: "cd dir jump", Description: "Show eval snippet to enable cd-on-exit from TUI"},
		{ID: "help", Title: "Show keyboard shortcuts", CLIHint: "?", Keywords: "keys guide", Description: "Open the keyboard shortcuts reference overlay"},
	}
}

// --- Bubble Tea messages ---

type workspaceLoadedMsg struct {
	snap *WorkspaceSnapshot
	err  error
}

type statusStreamMsg struct {
	gen    int
	update *StatusUpdate
	done   bool
	ch     <-chan tea.Msg
}

type jobProgressMsg struct {
	jobID  int
	update ProgressUpdate
	ch     <-chan tea.Msg
}

type jobDoneMsg struct {
	jobID   int
	summary string
	lines   []string
	err     error
	reload  bool
	refresh bool
	// Optional structured payloads handled on completion
	scan       *ScanSummary
	push       *PushResult
	pushRepo   *RepoItem
	mrDraft    *MRDraft
	mrRes      *CreateMRResult
	tagPrev    *TagPreview
	tagRes     *CreateTagResult
	prunePrev  *PruneReport
	pruneScope ScopeFilter
	pruneForce bool
	dedupPrev  *DedupReport
	dedupScope ScopeFilter
	pipelines  []cicd.Pipeline
	pipeRepo   *RepoItem
}

type pipelineWatchTickMsg struct {
	gen int
}

type pipelineUpdatedMsg struct {
	gen      int
	pipeline *cicd.Pipeline
	err      error
}

type servicesRefreshedMsg struct {
	services []ServiceItem
	err      error
	toast    string
}

type serviceLogTickMsg struct {
	path string
}

type serviceLogChunkMsg struct {
	path  string
	chunk ServiceLogChunk
	err   error
}

func waitChanCmd(ch <-chan tea.Msg) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}
