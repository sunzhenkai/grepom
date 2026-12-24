package tui

import (
	"context"
	"time"

	"github.com/wii/grepom/cicd"
	"github.com/wii/grepom/config"
	gitpkg "github.com/wii/grepom/git"
	"github.com/wii/grepom/provider"
	"github.com/wii/grepom/scanner"
	"github.com/wii/grepom/service"
)

// MaxConcurrency caps background worker pools inside the TUI.
const (
	DefaultStatusConcurrency = 8
	DefaultOpConcurrency     = 4
	MaxConcurrency           = 8
)

// RepoItem represents one repository row tracked by the TUI.
type RepoItem struct {
	Repo        provider.Repo
	FullPath    string
	Status      *gitpkg.Status // nil while initial check is in progress
	StatusReady bool
	Standalone  bool // true when representing current git dir without .grepom.yml
	LastNote    string
}

// GroupItem represents a virtual group, real group, or resource in the Groups tab.
type GroupItem struct {
	Kind        string // "vgroup", "group", "resource"
	Name        string
	Provider    string
	Resource    string
	Path        string
	URL         string
	Members     []string // for vgroup: member groups
	TotalRepos  int
	ClonedRepos int
	Enabled     bool
}

// ServiceItem merges configured service definitions from .grepom.yml with runtime records.
type ServiceItem struct {
	Name       string
	Status     string // "running", "exited", "stopped"
	PID        int
	Cwd        string
	Command    string
	LogPath    string
	Configured bool
	InRegistry bool
}

// WorkspaceSnapshot is the full non-blocking metadata snapshot loaded on start/reload.
type WorkspaceSnapshot struct {
	ConfigPath    string
	ConfigDir     string
	BaseDir       string
	Standalone    bool
	StandaloneGit bool
	Cwd           string
	Repos         []RepoItem // enabled repos shown in Repos tab
	AllReposCount int        // includes disabled/excluded
	Groups        []GroupItem
	Services      []ServiceItem
	VGroupNames   []string
	GroupNames    []string
	ResourceNames []string
	Config        *config.Config
}

// ScopeFilter narrows operations or views to a subset of repositories.
type ScopeFilter struct {
	Kind string // "", "vgroup", "group", "resource"
	Name string
}

// Label returns a human-readable badge for the scope filter.
func (s ScopeFilter) Label() string {
	if s.Kind == "" || s.Name == "" {
		return "All"
	}
	return s.Kind + ":" + s.Name
}

// ProgressUpdate reports incremental progress from background batch jobs.
type ProgressUpdate struct {
	Done    int
	Total   int
	Current string
	Line    string
}

// ProgressCallback receives progress updates from backend operations.
type ProgressCallback func(ProgressUpdate)

// StatusUpdate reports one repository's refreshed git status.
type StatusUpdate struct {
	FullPath string
	Status   *gitpkg.Status
}

// BatchResult summarizes a multi-repo clone/pull/sync operation.
type BatchResult struct {
	Action     string
	Succeeded  int
	Failed     int
	Skipped    int
	Discovered int
	NewAdded   int
	Lines      []string
}

// ScanFindingView is a pre-sanitized finding safe to render in the TUI.
type ScanFindingView struct {
	Repo     string
	File     string
	Line     int
	RuleID   string
	Severity scanner.Severity
	Masked   string
}

// ScanSummary holds structured secret scan results.
type ScanSummary struct {
	History        bool
	ScannedRepos   int
	GitleaksConfig string
	Findings       []ScanFindingView
	IgnoredCount   int
	IgnoredSummary string
	Errors         []string
}

// PushResult reports the outcome of a secret-protected push.
type PushResult struct {
	RepoName         string
	BlockedBySecrets bool
	Forced           bool
	Scan             *ScanSummary
	Output           string
}

// MRDraft holds auto-detected values used to pre-populate the Create MR/PR modal.
type MRDraft struct {
	RepoPath       string
	RepoName       string
	ProviderName   string
	ServerURL      string
	RemotePath     string
	Token          string
	OrganizationID string
	SourceBranch   string
	TargetBranch   string
	Title          string
	Body           string
	HasUnpushed    bool
	UnpushedCount  int
	ErrorHint      string
}

// CreateMRRequest carries user-confirmed values from the Create MR/PR form.
type CreateMRRequest struct {
	Draft     MRDraft
	Title     string
	Body      string
	Target    string
	DraftMode bool
	WebMode   bool
	PushFirst bool
}

// CreateMRResult summarizes an MR/PR creation or browser URL launch.
type CreateMRResult struct {
	Label         string // "PR" or "MR"
	Number        int
	Title         string
	URL           string
	AlreadyExists bool
	OpenedWeb     bool
}

// TagPreview previews the next version tag without modifying git state.
type TagPreview struct {
	RepoPath    string
	RepoName    string
	TestVersion bool
	LatestVTag  string
	NextTag     string
	FetchWarn   string
}

// CreateTagRequest carries user-confirmed tag creation options.
type CreateTagRequest struct {
	RepoPath    string
	RepoName    string
	Tag         string
	Message     string
	PushRemotes bool
}

// CreateTagResult reports tag creation and optional remote push status.
type CreateTagResult struct {
	Tag    string
	Pushed bool
	Lines  []string
}

// PruneEntry previews or reports one excluded repo considered for pruning.
type PruneEntry struct {
	Name     string
	FullPath string
	Category string // "safe_delete", "unsafe_delete", "not_cloned"
	Reason   string
}

// PruneReport summarizes a prune preview or apply run.
type PruneReport struct {
	Applied   bool
	Entries   []PruneEntry
	Deleted   int
	Skipped   int
	NotCloned int
	Errors    []string
}

// IntraDupItem represents one duplicate entry inside a single group.
type IntraDupItem struct {
	Group string
	Name  string
	URL   string
}

// CrossDupItem represents a URL appearing across multiple groups.
type CrossDupItem struct {
	URL    string
	Groups []string
}

// DedupReport summarizes a dedup preview or apply run.
type DedupReport struct {
	Applied   bool
	IntraDups []IntraDupItem
	CrossDups []CrossDupItem
	Removed   int
	Errors    []string
}

// AddResourceInput carries fields from the Add Resource form.
type AddResourceInput struct {
	Name     string
	Provider string
	URL      string
	Token    string
	SSHKey   string
}

// AddGroupInput carries fields from the Add Group form.
type AddGroupInput struct {
	Name      string
	Resource  string
	Path      string
	LocalPath string
	Recursive bool
}

// AddRepoInput carries fields from the Add Standalone Repo form.
type AddRepoInput struct {
	Name      string
	Resource  string
	URL       string
	LocalPath string
}

// ServiceLogChunk holds incremental log lines read from a service log file.
type ServiceLogChunk struct {
	Lines  []string
	Offset int64
}

// Backend isolates all git, config, provider, scanner, CI/CD, MR, and service
// operations behind a clean interface for deterministic TUI testing.
type Backend interface {
	LoadWorkspace() (*WorkspaceSnapshot, error)
	RefreshStatuses(ctx context.Context, repos []RepoItem, onUpdate func(StatusUpdate)) error

	CloneRepos(ctx context.Context, repos []RepoItem, concurrency int, onProgress ProgressCallback) (BatchResult, error)
	PullRepos(ctx context.Context, repos []RepoItem, force bool, concurrency int, onProgress ProgressCallback) (BatchResult, error)
	SyncGroups(ctx context.Context, scope ScopeFilter, onProgress ProgressCallback) (BatchResult, error)

	ScanRepos(ctx context.Context, repos []RepoItem, history bool, strict bool, onProgress ProgressCallback) (*ScanSummary, error)
	SafePush(ctx context.Context, repoItem RepoItem, forceSecrets bool) (*PushResult, error)

	PrepareMR(ctx context.Context, repoItem RepoItem) (*MRDraft, error)
	CreateMR(ctx context.Context, req CreateMRRequest) (*CreateMRResult, error)

	ListPipelines(ctx context.Context, repoItem RepoItem, limit int) ([]cicd.Pipeline, error)
	GetPipeline(ctx context.Context, repoItem RepoItem, pipelineID int) (*cicd.Pipeline, error)

	PreviewTag(ctx context.Context, repoItem RepoItem, testVersion bool) (*TagPreview, error)
	CreateTag(ctx context.Context, req CreateTagRequest) (*CreateTagResult, error)

	PreviewPrune(ctx context.Context, scope ScopeFilter, force bool) (*PruneReport, error)
	ApplyPrune(ctx context.Context, scope ScopeFilter, force bool) (*PruneReport, error)

	PreviewDedup(ctx context.Context, scope ScopeFilter) (*DedupReport, error)
	ApplyDedup(ctx context.Context, scope ScopeFilter) (*DedupReport, error)

	InitConfig(configPath, baseDir string) (string, error)
	AddResource(input AddResourceInput) error
	AddGroup(input AddGroupInput) error
	AddRepo(input AddRepoInput) error

	ListServices() ([]ServiceItem, error)
	StartService(name string) (*service.Record, error)
	StopService(name string, force bool) error
	RestartService(name string) (*service.Record, error)
	CleanServices() (int, error)
	TailServiceLogs(logPath string, lines int) (ServiceLogChunk, error)
	FollowServiceLogs(logPath string, offset int64) (ServiceLogChunk, error)
}

// NowFunc can be overridden in tests for deterministic timestamps.
var NowFunc = time.Now
