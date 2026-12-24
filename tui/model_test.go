package tui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/wii/grepom/cicd"
	"github.com/wii/grepom/config"
	gitpkg "github.com/wii/grepom/git"
	"github.com/wii/grepom/provider"
	"github.com/wii/grepom/scanner"
	"github.com/wii/grepom/service"
)

type fakeBackend struct {
	mu sync.Mutex

	snap            *WorkspaceSnapshot
	statusByPath    map[string]*gitpkg.Status
	pullCalls       []bool // force flag for each call
	cloneCalls      int
	syncScopes      []ScopeFilter
	scanCalls       []bool // history flag
	pushCalls       []bool // forceSecrets flag
	pushBlockFirst  bool
	mrCreated       []CreateMRRequest
	tagCreated      []CreateTagRequest
	prunePreviewed  int
	pruneApplied    int
	dedupPreviewed  int
	dedupApplied    int
	startedServices []string
	stoppedServices []string
	pipelines       []cicd.Pipeline
	nextPipeline    *cicd.Pipeline
	initCalls       int
}

func newFakeBackend() *fakeBackend {
	cfg := &config.Config{
		Base: "/tmp/ws",
		VirtualGroups: map[string]config.VirtualGroup{
			"work": {Groups: []string{"fe", "be"}},
		},
		Groups: []config.Group{
			{Name: "fe", Resource: "gl", Path: "org/fe"},
			{Name: "be", Resource: "gh", Path: "org/be"},
		},
		Resources: map[string]config.Resource{
			"gl": {Provider: "gitlab", URL: "gitlab.example.com"},
			"gh": {Provider: "github", URL: "github.com"},
		},
	}
	repos := []RepoItem{
		{
			Repo:     provider.Repo{Name: "web-app", GroupName: "fe", Resource: "gl", Provider: "gitlab", SSHURL: "git@gitlab.example.com:org/fe/web-app.git"},
			FullPath: "/tmp/ws/fe/web-app",
		},
		{
			Repo:     provider.Repo{Name: "api-srv", GroupName: "be", Resource: "gh", Provider: "github", SSHURL: "git@github.com:org/be/api-srv.git"},
			FullPath: "/tmp/ws/be/api-srv",
		},
		{
			Repo:     provider.Repo{Name: "missing-lib", GroupName: "fe", Resource: "gl", Provider: "gitlab", SSHURL: "git@gitlab.example.com:org/fe/missing-lib.git"},
			FullPath: "/tmp/ws/fe/missing-lib",
		},
	}
	return &fakeBackend{
		snap: &WorkspaceSnapshot{
			ConfigPath:    "/tmp/ws/.grepom.yml",
			ConfigDir:     "/tmp/ws",
			BaseDir:       "/tmp/ws",
			Repos:         repos,
			AllReposCount: len(repos),
			VGroupNames:   []string{"work"},
			GroupNames:    []string{"fe", "be"},
			ResourceNames: []string{"gh", "gl"},
			Config:        cfg,
			Groups: []GroupItem{
				{Kind: "vgroup", Name: "work", Members: []string{"fe", "be"}, TotalRepos: 3, ClonedRepos: 2, Enabled: true},
				{Kind: "group", Name: "fe", Resource: "gl", Path: "org/fe", TotalRepos: 2, ClonedRepos: 1, Enabled: true},
				{Kind: "group", Name: "be", Resource: "gh", Path: "org/be", TotalRepos: 1, ClonedRepos: 1, Enabled: true},
				{Kind: "resource", Name: "gh", Provider: "github", URL: "github.com", TotalRepos: 1, ClonedRepos: 1, Enabled: true},
				{Kind: "resource", Name: "gl", Provider: "gitlab", URL: "gitlab.example.com", TotalRepos: 2, ClonedRepos: 1, Enabled: true},
			},
			Services: []ServiceItem{
				{Name: "api", Status: "stopped", Cwd: "/tmp/ws/be/api-srv", Command: "make dev", LogPath: "/tmp/api.log", Configured: true},
				{Name: "web", Status: "running", PID: 1234, Cwd: "/tmp/ws/fe/web-app", Command: "pnpm dev", LogPath: "/tmp/web.log", Configured: true, InRegistry: true},
			},
		},
		statusByPath: map[string]*gitpkg.Status{
			"/tmp/ws/fe/web-app":     {Cloned: true, Clean: false, Dirty: 2, Branch: "feat-ui"},
			"/tmp/ws/be/api-srv":     {Cloned: true, Clean: true, Ahead: 1, Branch: "main"},
			"/tmp/ws/fe/missing-lib": {Cloned: false},
		},
		pipelines: []cicd.Pipeline{
			{ID: 101, Branch: "main", SHA: "abc1234", Status: cicd.StatusRunning, Duration: 12 * time.Second, URL: "https://example.com/pipelines/101"},
		},
		nextPipeline: &cicd.Pipeline{
			ID: 101, Branch: "main", SHA: "abc1234", Status: cicd.StatusSuccess, Duration: 25 * time.Second, URL: "https://example.com/pipelines/101",
		},
	}
}

func (f *fakeBackend) LoadWorkspace() (*WorkspaceSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := *f.snap
	cp.Repos = append([]RepoItem(nil), f.snap.Repos...)
	cp.Groups = append([]GroupItem(nil), f.snap.Groups...)
	cp.Services = append([]ServiceItem(nil), f.snap.Services...)
	return &cp, nil
}

func (f *fakeBackend) RefreshStatuses(_ context.Context, repos []RepoItem, onUpdate func(StatusUpdate)) error {
	f.mu.Lock()
	stMap := make(map[string]*gitpkg.Status, len(f.statusByPath))
	for k, v := range f.statusByPath {
		c := *v
		stMap[k] = &c
	}
	f.mu.Unlock()
	for _, r := range repos {
		if st, ok := stMap[r.FullPath]; ok && onUpdate != nil {
			onUpdate(StatusUpdate{FullPath: r.FullPath, Status: st})
		}
	}
	return nil
}

func (f *fakeBackend) CloneRepos(_ context.Context, repos []RepoItem, _ int, _ ProgressCallback) (BatchResult, error) {
	f.mu.Lock()
	f.cloneCalls++
	f.mu.Unlock()
	return BatchResult{Action: "clone", Succeeded: len(repos), Lines: []string{"✓ cloned"}}, nil
}

func (f *fakeBackend) PullRepos(_ context.Context, repos []RepoItem, force bool, _ int, _ ProgressCallback) (BatchResult, error) {
	f.mu.Lock()
	f.pullCalls = append(f.pullCalls, force)
	f.mu.Unlock()
	return BatchResult{Action: "pull", Succeeded: len(repos), Lines: []string{"✓ pulled"}}, nil
}

func (f *fakeBackend) SyncGroups(_ context.Context, scope ScopeFilter, _ ProgressCallback) (BatchResult, error) {
	f.mu.Lock()
	f.syncScopes = append(f.syncScopes, scope)
	f.mu.Unlock()
	return BatchResult{Action: "sync", Succeeded: 1, Discovered: 3, NewAdded: 1, Lines: []string{"✓ synced"}}, nil
}

func (f *fakeBackend) ScanRepos(_ context.Context, repos []RepoItem, history bool, _ bool, _ ProgressCallback) (*ScanSummary, error) {
	f.mu.Lock()
	f.scanCalls = append(f.scanCalls, history)
	f.mu.Unlock()
	return &ScanSummary{
		History:        history,
		ScannedRepos:   len(repos),
		IgnoredCount:   1,
		IgnoredSummary: "1 placeholder",
	}, nil
}

func (f *fakeBackend) SafePush(_ context.Context, repoItem RepoItem, forceSecrets bool) (*PushResult, error) {
	f.mu.Lock()
	f.pushCalls = append(f.pushCalls, forceSecrets)
	block := f.pushBlockFirst && !forceSecrets
	f.mu.Unlock()
	if block {
		return &PushResult{
			RepoName:         repoItem.Repo.Name,
			BlockedBySecrets: true,
			Scan: &ScanSummary{
				ScannedRepos: 1,
				Findings: []ScanFindingView{
					{Repo: repoItem.Repo.Name, File: "secret.env", Line: 1, RuleID: "generic-api-key", Severity: scanner.SeverityHigh, Masked: "tok_****9999"},
				},
			},
		}, nil
	}
	return &PushResult{RepoName: repoItem.Repo.Name, Forced: forceSecrets, Output: "Everything up-to-date"}, nil
}

func (f *fakeBackend) PrepareMR(_ context.Context, repoItem RepoItem) (*MRDraft, error) {
	return &MRDraft{
		RepoPath:      repoItem.FullPath,
		RepoName:      repoItem.Repo.Name,
		ProviderName:  "gitlab",
		SourceBranch:  "feat-ui",
		TargetBranch:  "main",
		Title:         "feat: add ui",
		HasUnpushed:   true,
		UnpushedCount: 2,
	}, nil
}

func (f *fakeBackend) CreateMR(_ context.Context, req CreateMRRequest) (*CreateMRResult, error) {
	f.mu.Lock()
	f.mrCreated = append(f.mrCreated, req)
	f.mu.Unlock()
	return &CreateMRResult{Label: "MR", Number: 42, Title: req.Title, URL: "https://gitlab.example.com/org/fe/web-app/-/merge_requests/42"}, nil
}

func (f *fakeBackend) ListPipelines(_ context.Context, _ RepoItem, _ int) ([]cicd.Pipeline, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]cicd.Pipeline(nil), f.pipelines...), nil
}

func (f *fakeBackend) GetPipeline(_ context.Context, _ RepoItem, _ int) (*cicd.Pipeline, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.nextPipeline == nil {
		return nil, nil
	}
	cp := *f.nextPipeline
	return &cp, nil
}

func (f *fakeBackend) PreviewTag(_ context.Context, repoItem RepoItem, testVersion bool) (*TagPreview, error) {
	next := "v0.1.0"
	if testVersion {
		next = "t0.1.0.0"
	}
	return &TagPreview{RepoPath: repoItem.FullPath, RepoName: repoItem.Repo.Name, TestVersion: testVersion, LatestVTag: "v0.0.9", NextTag: next}, nil
}

func (f *fakeBackend) CreateTag(_ context.Context, req CreateTagRequest) (*CreateTagResult, error) {
	f.mu.Lock()
	f.tagCreated = append(f.tagCreated, req)
	f.mu.Unlock()
	return &CreateTagResult{Tag: req.Tag, Pushed: req.PushRemotes, Lines: []string{"✓ created " + req.Tag}}, nil
}

func (f *fakeBackend) PreviewPrune(_ context.Context, _ ScopeFilter, _ bool) (*PruneReport, error) {
	f.mu.Lock()
	f.prunePreviewed++
	f.mu.Unlock()
	return &PruneReport{
		Deleted: 1,
		Entries: []PruneEntry{{Name: "old-repo", FullPath: "/tmp/ws/fe/old-repo", Category: "safe_delete", Reason: "clean"}},
	}, nil
}

func (f *fakeBackend) ApplyPrune(_ context.Context, _ ScopeFilter, _ bool) (*PruneReport, error) {
	f.mu.Lock()
	f.pruneApplied++
	f.mu.Unlock()
	return &PruneReport{Applied: true, Deleted: 1}, nil
}

func (f *fakeBackend) PreviewDedup(_ context.Context, _ ScopeFilter) (*DedupReport, error) {
	f.mu.Lock()
	f.dedupPreviewed++
	f.mu.Unlock()
	return &DedupReport{
		IntraDups: []IntraDupItem{{Group: "fe", Name: "dup-web", URL: "https://gitlab.example.com/org/fe/web-app.git"}},
	}, nil
}

func (f *fakeBackend) ApplyDedup(_ context.Context, _ ScopeFilter) (*DedupReport, error) {
	f.mu.Lock()
	f.dedupApplied++
	f.mu.Unlock()
	return &DedupReport{Applied: true, Removed: 1}, nil
}

func (f *fakeBackend) InitConfig(configPath, _ string) (string, error) {
	f.mu.Lock()
	f.initCalls++
	f.mu.Unlock()
	return configPath, nil
}

func (f *fakeBackend) AddResource(AddResourceInput) error { return nil }
func (f *fakeBackend) AddGroup(AddGroupInput) error       { return nil }
func (f *fakeBackend) AddRepo(AddRepoInput) error         { return nil }

func (f *fakeBackend) ListServices() ([]ServiceItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ServiceItem(nil), f.snap.Services...), nil
}

func (f *fakeBackend) StartService(name string) (*service.Record, error) {
	f.mu.Lock()
	f.startedServices = append(f.startedServices, name)
	f.mu.Unlock()
	return &service.Record{Name: name, PID: 5678}, nil
}

func (f *fakeBackend) StopService(name string, _ bool) error {
	f.mu.Lock()
	f.stoppedServices = append(f.stoppedServices, name)
	f.mu.Unlock()
	return nil
}

func (f *fakeBackend) RestartService(name string) (*service.Record, error) {
	return &service.Record{Name: name, PID: 9012}, nil
}

func (f *fakeBackend) CleanServices() (int, error) { return 1, nil }

func (f *fakeBackend) TailServiceLogs(_ string, _ int) (ServiceLogChunk, error) {
	return ServiceLogChunk{Lines: []string{"booting...", "listening on :8080"}, Offset: 32}, nil
}

func (f *fakeBackend) FollowServiceLogs(_ string, offset int64) (ServiceLogChunk, error) {
	return ServiceLogChunk{Lines: []string{"GET /health 200"}, Offset: offset + 16}, nil
}

// drainCmd runs tea.Cmd chains synchronously (with a step cap) for deterministic tests.
func drainCmd(m Model, cmd tea.Cmd, maxSteps int) Model {
	if maxSteps <= 0 {
		maxSteps = 40
	}
	queue := []tea.Cmd{cmd}
	steps := 0
	for len(queue) > 0 && steps < maxSteps {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		steps++
		msg := c()
		if msg == nil {
			continue
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, bc := range batch {
				queue = append(queue, bc)
			}
			continue
		}
		// Avoid blocking on timer ticks in synchronous tests.
		switch msg.(type) {
		case pipelineWatchTickMsg, serviceLogTickMsg:
			continue
		}
		nextM, nextCmd := m.Update(msg)
		m = nextM.(Model)
		if nextCmd != nil {
			queue = append(queue, nextCmd)
		}
	}
	return m
}

func pressKey(m Model, key string) (Model, tea.Cmd) {
	var msg tea.KeyMsg
	switch key {
	case "enter":
		msg = tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		msg = tea.KeyMsg{Type: tea.KeyTab}
	case "shift+tab":
		msg = tea.KeyMsg{Type: tea.KeyShiftTab}
	case "down":
		msg = tea.KeyMsg{Type: tea.KeyDown}
	case "up":
		msg = tea.KeyMsg{Type: tea.KeyUp}
	case " ":
		msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	case "ctrl+p":
		msg = tea.KeyMsg{Type: tea.KeyCtrlP}
	case "ctrl+s":
		msg = tea.KeyMsg{Type: tea.KeyCtrlS}
	case "ctrl+x":
		msg = tea.KeyMsg{Type: tea.KeyCtrlX}
	default:
		msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
	}
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func loadedModel(fb *fakeBackend, opts Options) Model {
	m := NewModel(context.Background(), fb, opts)
	return drainCmd(m, m.Init(), 50)
}

func TestModel_FilterSearchScopeAndMultiSelect(t *testing.T) {
	fb := newFakeBackend()
	m := loadedModel(fb, Options{})

	if len(m.visibleRepos()) != 3 {
		t.Fatalf("expected 3 loaded repos, got %d", len(m.visibleRepos()))
	}
	counts := m.repoCounts()
	if counts.Dirty != 1 || counts.Ahead != 1 || counts.NotCloned != 1 || counts.Attention != 2 {
		t.Fatalf("unexpected counts: %+v", counts)
	}

	// Cycle status filter to Attention (dirty + ahead = 2)
	m, _ = pressKey(m, "f")
	if m.statusFilter != FilterAttention || len(m.visibleRepos()) != 2 {
		t.Fatalf("expected Attention filter with 2 repos, got filter=%v count=%d", m.statusFilter, len(m.visibleRepos()))
	}

	// Reset back to All via cycling
	for m.statusFilter != FilterAll {
		m, _ = pressKey(m, "f")
	}

	// Search by keyword
	m, _ = pressKey(m, "/")
	for _, ch := range "api" {
		m, _ = pressKey(m, string(ch))
	}
	m, _ = pressKey(m, "enter")
	vis := m.visibleRepos()
	if len(vis) != 1 || vis[0].Repo.Name != "api-srv" {
		t.Fatalf("expected search to match api-srv only, got %+v", vis)
	}
	// Esc clears search
	m, _ = pressKey(m, "esc")
	if len(m.visibleRepos()) != 3 {
		t.Fatalf("expected Esc to restore all 3 repos, got %d", len(m.visibleRepos()))
	}

	// Groups tab Enter filters Repos to that group
	m, _ = pressKey(m, "2")
	if m.tab != TabGroups {
		t.Fatalf("expected TabGroups, got %v", m.tab)
	}
	m, _ = pressKey(m, "down") // select "fe" group
	m, _ = pressKey(m, "enter")
	if m.tab != TabRepos || m.activeScope() != (ScopeFilter{Kind: "group", Name: "fe"}) {
		t.Fatalf("expected Enter on Groups tab to filter Repos to group:fe, got tab=%v scope=%+v", m.tab, m.activeScope())
	}
	if len(m.visibleRepos()) != 2 {
		t.Fatalf("expected 2 repos in group fe, got %d", len(m.visibleRepos()))
	}

	// Multi-select all visible repos
	m, _ = pressKey(m, "a")
	if len(m.actionTargetRepos()) != 2 {
		t.Fatalf("expected 2 selected targets, got %d", len(m.actionTargetRepos()))
	}
}

func TestModel_GenerationDiscardsStaleStatusUpdates(t *testing.T) {
	fb := newFakeBackend()
	m := loadedModel(fb, Options{})

	// Current generation is 1; web-app is dirty(2)
	oldGen := m.refreshGen
	m.refreshGen = oldGen + 1

	// Deliver stale status from oldGen claiming web-app is clean
	stale := statusStreamMsg{
		gen: oldGen,
		update: &StatusUpdate{
			FullPath: "/tmp/ws/fe/web-app",
			Status:   &gitpkg.Status{Cloned: true, Clean: true, Branch: "stale-branch"},
		},
	}
	next, _ := m.Update(stale)
	m = next.(Model)

	if m.snap.Repos[0].Status.Clean || m.snap.Repos[0].Status.Branch == "stale-branch" {
		t.Fatalf("stale status update from old generation must be discarded, got %+v", m.snap.Repos[0].Status)
	}
}

func TestModel_DestructiveOperationsRequireConfirmation(t *testing.T) {
	fb := newFakeBackend()
	fb.pushBlockFirst = true
	m := loadedModel(fb, Options{})

	// 1. Force Pull: pressing P opens confirmation; pressing n cancels without calling PullRepos
	m, _ = pressKey(m, "P")
	if m.modal != ModalConfirm || m.confirm == nil || m.confirm.Action != "force-pull" {
		t.Fatalf("expected force-pull confirm modal, got modal=%v", m.modal)
	}
	m, _ = pressKey(m, "n")
	if len(fb.pullCalls) != 0 {
		t.Fatalf("canceling force-pull must not call PullRepos, got %v", fb.pullCalls)
	}
	// Confirming with y executes force pull
	m, _ = pressKey(m, "P")
	m, cmd := pressKey(m, "y")
	m = drainCmd(m, cmd, 20)
	if len(fb.pullCalls) != 1 || !fb.pullCalls[0] {
		t.Fatalf("expected 1 force pull call after confirmation, got %v", fb.pullCalls)
	}

	// 2. Safe Push blocked by secrets -> prompts force push; canceling does NOT force push
	m, cmd = pressKey(m, "u")
	m = drainCmd(m, cmd, 20)
	if m.modal != ModalConfirm || m.confirm == nil || m.confirm.Action != "force-push" {
		t.Fatalf("expected force-push confirm modal after secret block, got modal=%v", m.modal)
	}
	m, _ = pressKey(m, "n")
	if len(fb.pushCalls) != 1 || fb.pushCalls[0] {
		t.Fatalf("canceling force-push must not run forced push, got %v", fb.pushCalls)
	}
	// Confirming runs force push
	m, cmd = pressKey(m, "u")
	m = drainCmd(m, cmd, 20)
	m, cmd = pressKey(m, "y")
	m = drainCmd(m, cmd, 20)
	if len(fb.pushCalls) != 3 || !fb.pushCalls[2] {
		t.Fatalf("expected forced push on confirmation, got %v", fb.pushCalls)
	}

	// 3. Prune via Command Palette: dry-run preview first, cancel does NOT delete, confirm applies
	m, _ = pressKey(m, ":")
	for _, ch := range "prune" {
		m, _ = pressKey(m, string(ch))
	}
	m, cmd = pressKey(m, "enter")
	m = drainCmd(m, cmd, 20)
	if fb.prunePreviewed != 1 || fb.pruneApplied != 0 || m.modal != ModalConfirm {
		t.Fatalf("prune must preview and prompt confirm first: preview=%d apply=%d modal=%v", fb.prunePreviewed, fb.pruneApplied, m.modal)
	}
	m, _ = pressKey(m, "n")
	if fb.pruneApplied != 0 {
		t.Fatal("canceling prune confirm must not delete repos")
	}

	// 4. Dedup via Command Palette: preview first, confirm applies
	m, _ = pressKey(m, ":")
	for _, ch := range "dedup" {
		m, _ = pressKey(m, string(ch))
	}
	m, cmd = pressKey(m, "enter")
	m = drainCmd(m, cmd, 20)
	if fb.dedupPreviewed != 1 || fb.dedupApplied != 0 || m.modal != ModalConfirm {
		t.Fatalf("dedup must preview and prompt confirm first: preview=%d apply=%d modal=%v", fb.dedupPreviewed, fb.dedupApplied, m.modal)
	}
	m, cmd = pressKey(m, "y")
	m = drainCmd(m, cmd, 20)
	if fb.dedupApplied != 1 {
		t.Fatalf("expected ApplyDedup after confirmation, got %d", fb.dedupApplied)
	}

	// 5. Tag preview opens form; Esc cancels without creating; Ctrl+S submits
	m, cmd = pressKey(m, "t")
	m = drainCmd(m, cmd, 20)
	if m.modal != ModalForm || m.form == nil || m.form.Kind != "create-tag" {
		t.Fatalf("expected create-tag form modal, got modal=%v", m.modal)
	}
	m, _ = pressKey(m, "esc")
	if len(fb.tagCreated) != 0 {
		t.Fatal("canceling tag form must not create tag")
	}
	m, cmd = pressKey(m, "t")
	m = drainCmd(m, cmd, 20)
	m, cmd = pressKey(m, "ctrl+s")
	m = drainCmd(m, cmd, 20)
	if len(fb.tagCreated) != 1 || fb.tagCreated[0].Tag != "v0.1.0" {
		t.Fatalf("expected tag v0.1.0 to be created, got %+v", fb.tagCreated)
	}
}

func TestModel_MRPipelinesServicesAndPrintDir(t *testing.T) {
	fb := newFakeBackend()
	m := loadedModel(fb, Options{PrintDir: true})

	// Create MR form flow
	m, cmd := pressKey(m, "m")
	m = drainCmd(m, cmd, 20)
	if m.modal != ModalForm || m.form == nil || m.form.Kind != "create-mr" {
		t.Fatalf("expected create-mr form, got modal=%v", m.modal)
	}
	m, cmd = pressKey(m, "ctrl+s")
	m = drainCmd(m, cmd, 20)
	if len(fb.mrCreated) != 1 || fb.mrCreated[0].Title != "feat: add ui" {
		t.Fatalf("expected MR creation with pre-filled title, got %+v", fb.mrCreated)
	}
	// Close MR result text modal
	m, _ = pressKey(m, "esc")

	// Pipelines modal + watch toggle -> terminal state auto-stops watch
	m, cmd = pressKey(m, "w")
	m = drainCmd(m, cmd, 20)
	if m.modal != ModalPipelines || m.pipelines == nil || len(m.pipelines.Pipelines) != 1 {
		t.Fatalf("expected pipelines modal with 1 pipeline, got modal=%v", m.modal)
	}
	m, _ = pressKey(m, "w")
	if !m.pipelines.Watching {
		t.Fatal("expected watching=true after pressing w")
	}
	gen := m.pipelines.WatchGen
	nextM, tickCmd := m.Update(pipelineWatchTickMsg{gen: gen})
	m = drainCmd(nextM.(Model), tickCmd, 10)
	if m.pipelines.Watching {
		t.Fatal("expected watch to stop automatically upon terminal pipeline status")
	}
	if m.pipelines.Pipelines[0].Status != cicd.StatusSuccess {
		t.Fatalf("expected updated pipeline status success, got %v", m.pipelines.Pipelines[0].Status)
	}
	m, _ = pressKey(m, "esc")

	// Services tab start & stop & logs
	m, cmd = pressKey(m, "3")
	m = drainCmd(m, cmd, 10)
	if m.tab != TabServices {
		t.Fatalf("expected TabServices, got %v", m.tab)
	}
	m, cmd = pressKey(m, "u")
	m = drainCmd(m, cmd, 10)
	if len(fb.startedServices) != 1 || fb.startedServices[0] != "api" {
		t.Fatalf("expected api service to be started, got %v", fb.startedServices)
	}
	m, _ = pressKey(m, "l")
	if m.modal != ModalText || !strings.Contains(m.textView.Title, "Service Logs") {
		t.Fatalf("expected service logs modal, got modal=%v title=%q", m.modal, m.textView.Title)
	}
	m, _ = pressKey(m, "esc")

	// Back to Repos tab and press G in --print-dir mode to jump
	m, _ = pressKey(m, "1")
	m, _ = pressKey(m, "G")
	if !m.quitting || m.SelectedJumpDir() != "/tmp/ws/fe/web-app" {
		t.Fatalf("expected quitting with jump dir /tmp/ws/fe/web-app, got quitting=%v dir=%q", m.quitting, m.SelectedJumpDir())
	}
}
