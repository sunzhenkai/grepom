package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/wii/grepom/cicd"
	"github.com/wii/grepom/config"
	gitpkg "github.com/wii/grepom/git"
	"github.com/wii/grepom/mergerequest"
	"github.com/wii/grepom/provider"
	"github.com/wii/grepom/repo"
	"github.com/wii/grepom/scanner"
	"github.com/wii/grepom/service"
)

// RealBackend implements Backend against the local filesystem, git, config, and providers.
type RealBackend struct {
	explicitConfigPath string
	workDir            string

	mu         sync.RWMutex
	configPath string
	configDir  string
	cfg        *config.Config
	svcMgr     *service.Manager
}

// NewRealBackend constructs a Backend bound to an optional explicit config path and working directory.
func NewRealBackend(explicitConfigPath, workDir string) *RealBackend {
	return &RealBackend{
		explicitConfigPath: explicitConfigPath,
		workDir:            workDir,
	}
}

func (b *RealBackend) cwd() string {
	if b.workDir != "" {
		return b.workDir
	}
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	return dir
}

func (b *RealBackend) findConfig() (string, error) {
	if b.explicitConfigPath != "" {
		if _, err := os.Stat(b.explicitConfigPath); err != nil {
			return "", fmt.Errorf("%w: %s", config.ErrConfigNotFound, b.explicitConfigPath)
		}
		return filepath.Abs(b.explicitConfigPath)
	}
	dir := b.cwd()
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		candidate := filepath.Join(absDir, ".grepom.yml")
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
		parent := filepath.Dir(absDir)
		if parent == absDir {
			return "", config.ErrConfigNotFound
		}
		absDir = parent
	}
}

func (b *RealBackend) LoadWorkspace() (*WorkspaceSnapshot, error) {
	cwd := b.cwd()
	snap := &WorkspaceSnapshot{Cwd: cwd}

	cfgPath, err := b.findConfig()
	if err != nil {
		if b.explicitConfigPath != "" || !config.IsConfigNotFound(err) {
			return nil, err
		}
		// Standalone mode: no .grepom.yml found.
		snap.Standalone = true
		b.mu.Lock()
		b.configPath = ""
		b.configDir = ""
		b.cfg = nil
		b.mu.Unlock()

		if root, gitErr := gitpkg.RepoRoot(cwd); gitErr == nil {
			snap.StandaloneGit = true
			remoteURL, _ := gitpkg.GetRemoteURL(root, "origin")
			snap.Repos = []RepoItem{
				{
					Repo: provider.Repo{
						Name:     filepath.Base(root),
						Path:     root,
						CloneURL: remoteURL,
						SSHURL:   remoteURL,
					},
					FullPath:   root,
					Standalone: true,
				},
			}
			snap.AllReposCount = 1
		}
		if mgr, mgrErr := service.NewManager("", nil); mgrErr == nil {
			b.mu.Lock()
			b.svcMgr = mgr
			b.mu.Unlock()
			if svcs, listErr := b.ListServices(); listErr == nil {
				snap.Services = svcs
			}
		}
		return snap, nil
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	cfgDir := filepath.Dir(cfgPath)
	config.ResolveBasePath(cfg, cfgDir)

	mgr, _ := service.NewManager(cfgPath, cfg.Services)

	b.mu.Lock()
	b.configPath = cfgPath
	b.configDir = cfgDir
	b.cfg = cfg
	b.svcMgr = mgr
	b.mu.Unlock()

	resolver := repo.NewResolver(cfg)
	allRepos, err := resolver.ResolveMetadata(repo.Filter{IncludeDisabled: true})
	if err != nil {
		return nil, err
	}

	snap.ConfigPath = cfgPath
	snap.ConfigDir = cfgDir
	snap.BaseDir = cfg.Base
	snap.Config = cfg
	snap.AllReposCount = len(allRepos)

	groupTotals := make(map[string]int)
	groupCloned := make(map[string]int)
	resTotals := make(map[string]int)
	resCloned := make(map[string]int)

	for _, r := range allRepos {
		if r.DisabledReason != "" {
			continue
		}
		fullPath := repo.FullPath(cfg.Base, r)
		cloned := gitpkg.IsCloned(fullPath)
		if r.GroupName != "" {
			groupTotals[r.GroupName]++
			if cloned {
				groupCloned[r.GroupName]++
			}
		}
		if r.Resource != "" {
			resTotals[r.Resource]++
			if cloned {
				resCloned[r.Resource]++
			}
		}
		snap.Repos = append(snap.Repos, RepoItem{
			Repo:     r,
			FullPath: fullPath,
		})
	}

	// Virtual groups (sorted)
	vnames := make([]string, 0, len(cfg.VirtualGroups))
	for name := range cfg.VirtualGroups {
		vnames = append(vnames, name)
	}
	sort.Strings(vnames)
	snap.VGroupNames = vnames
	for _, name := range vnames {
		vg := cfg.VirtualGroups[name]
		total := 0
		cloned := 0
		for _, gn := range vg.Groups {
			total += groupTotals[gn]
			cloned += groupCloned[gn]
		}
		for _, rn := range vg.Repos {
			for _, item := range snap.Repos {
				if item.Repo.GroupName == "" && item.Repo.Name == rn {
					total++
					if gitpkg.IsCloned(item.FullPath) {
						cloned++
					}
					break
				}
			}
		}
		snap.Groups = append(snap.Groups, GroupItem{
			Kind:        "vgroup",
			Name:        name,
			Members:     append([]string(nil), vg.Groups...),
			TotalRepos:  total,
			ClonedRepos: cloned,
			Enabled:     true,
		})
	}

	// Real groups
	for _, g := range cfg.Groups {
		snap.GroupNames = append(snap.GroupNames, g.Name)
		enabled := g.IsEnabled()
		if res, ok := cfg.Resources[g.Resource]; ok && !res.IsEnabled() {
			enabled = false
		}
		snap.Groups = append(snap.Groups, GroupItem{
			Kind:        "group",
			Name:        g.Name,
			Resource:    g.Resource,
			Path:        g.Path,
			TotalRepos:  groupTotals[g.Name],
			ClonedRepos: groupCloned[g.Name],
			Enabled:     enabled,
		})
	}

	// Resources (sorted)
	rnames := make([]string, 0, len(cfg.Resources))
	for name := range cfg.Resources {
		rnames = append(rnames, name)
	}
	sort.Strings(rnames)
	snap.ResourceNames = rnames
	for _, name := range rnames {
		res := cfg.Resources[name]
		snap.Groups = append(snap.Groups, GroupItem{
			Kind:        "resource",
			Name:        name,
			Provider:    res.Provider,
			URL:         res.URL,
			TotalRepos:  resTotals[name],
			ClonedRepos: resCloned[name],
			Enabled:     res.IsEnabled(),
		})
	}

	if svcs, listErr := b.ListServices(); listErr == nil {
		snap.Services = svcs
	}

	return snap, nil
}

func clampConcurrency(c, def int) int {
	if c <= 0 {
		c = def
	}
	if c > MaxConcurrency {
		c = MaxConcurrency
	}
	return c
}

func (b *RealBackend) RefreshStatuses(ctx context.Context, repos []RepoItem, onUpdate func(StatusUpdate)) error {
	if len(repos) == 0 {
		return nil
	}
	workers := clampConcurrency(DefaultStatusConcurrency, DefaultStatusConcurrency)
	if len(repos) < workers {
		workers = len(repos)
	}
	jobs := make(chan RepoItem, len(repos))
	for _, item := range repos {
		jobs <- item
	}
	close(jobs)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				if ctx.Err() != nil {
					return
				}
				st := gitpkg.GetStatus(item.FullPath)
				if ctx.Err() != nil {
					return
				}
				if onUpdate != nil {
					onUpdate(StatusUpdate{FullPath: item.FullPath, Status: st})
				}
			}
		}()
	}
	wg.Wait()
	return ctx.Err()
}

func (b *RealBackend) CloneRepos(ctx context.Context, repos []RepoItem, concurrency int, onProgress ProgressCallback) (BatchResult, error) {
	res := BatchResult{Action: "clone"}
	var targets []RepoItem
	for _, item := range repos {
		if gitpkg.IsCloned(item.FullPath) {
			res.Skipped++
			continue
		}
		targets = append(targets, item)
	}
	if len(targets) == 0 {
		res.Lines = append(res.Lines, "All selected repositories are already cloned.")
		return res, nil
	}

	workers := clampConcurrency(concurrency, DefaultOpConcurrency)
	if len(targets) < workers {
		workers = len(targets)
	}

	jobs := make(chan RepoItem, len(targets))
	for _, t := range targets {
		jobs <- t
	}
	close(jobs)

	var (
		mu   sync.Mutex
		done int
		wg   sync.WaitGroup
	)
	total := len(targets)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				if ctx.Err() != nil {
					return
				}
				if onProgress != nil {
					mu.Lock()
					d := done
					mu.Unlock()
					onProgress(ProgressUpdate{Done: d, Total: total, Current: item.Repo.Name})
				}

				r := item.Repo
				err := repo.ResolveRepoToken(&r)
				var logText string
				if err == nil {
					var buf bytes.Buffer
					opts := gitpkg.CloneOptions{
						Token:          r.Token,
						Provider:       r.Provider,
						SSHKey:         r.SSHKey,
						HasGroupToken:  r.HasGroupToken,
						HasGroupSSHKey: r.HasGroupSSHKey,
						PreferHTTPS:    r.PreferHTTPS,
						LogWriter:      &buf,
					}
					err = gitpkg.Clone(item.FullPath, r.SSHURL, r.CloneURL, opts)
					logText = strings.TrimSpace(buf.String())
				}

				mu.Lock()
				done++
				var line string
				if err != nil {
					res.Failed++
					line = fmt.Sprintf("✗ %s: %v", r.Name, err)
					res.Lines = append(res.Lines, line)
					if logText != "" {
						res.Lines = append(res.Lines, "  "+strings.ReplaceAll(logText, "\n", "\n  "))
					}
				} else {
					res.Succeeded++
					line = fmt.Sprintf("✓ %s cloned", r.Name)
					res.Lines = append(res.Lines, line)
				}
				d := done
				mu.Unlock()

				if onProgress != nil {
					onProgress(ProgressUpdate{Done: d, Total: total, Current: r.Name, Line: line})
				}
			}
		}()
	}
	wg.Wait()
	return res, ctx.Err()
}

func (b *RealBackend) PullRepos(ctx context.Context, repos []RepoItem, force bool, concurrency int, onProgress ProgressCallback) (BatchResult, error) {
	action := "pull"
	if force {
		action = "pull --force"
	}
	res := BatchResult{Action: action}
	var targets []RepoItem

	for _, item := range repos {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if !gitpkg.IsCloned(item.FullPath) {
			res.Skipped++
			res.Lines = append(res.Lines, fmt.Sprintf("- %s: skipped (not cloned)", item.Repo.Name))
			continue
		}
		if !force {
			ok, reason := gitpkg.CheckPullSafety(item.FullPath)
			if !ok {
				res.Skipped++
				res.Lines = append(res.Lines, fmt.Sprintf("- %s: skipped (%s)", item.Repo.Name, reason))
				continue
			}
		}
		targets = append(targets, item)
	}

	if len(targets) == 0 {
		if len(res.Lines) == 0 {
			res.Lines = append(res.Lines, "No eligible repositories to pull.")
		}
		return res, nil
	}

	workers := clampConcurrency(concurrency, DefaultOpConcurrency)
	if len(targets) < workers {
		workers = len(targets)
	}
	jobs := make(chan RepoItem, len(targets))
	for _, t := range targets {
		jobs <- t
	}
	close(jobs)

	var (
		mu   sync.Mutex
		done int
		wg   sync.WaitGroup
	)
	total := len(targets)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				if ctx.Err() != nil {
					return
				}
				if onProgress != nil {
					mu.Lock()
					d := done
					mu.Unlock()
					onProgress(ProgressUpdate{Done: d, Total: total, Current: item.Repo.Name})
				}

				err := gitpkg.Pull(item.FullPath)

				mu.Lock()
				done++
				var line string
				if err != nil {
					res.Failed++
					line = fmt.Sprintf("✗ %s: %v", item.Repo.Name, err)
				} else {
					res.Succeeded++
					line = fmt.Sprintf("✓ %s pulled", item.Repo.Name)
				}
				res.Lines = append(res.Lines, line)
				d := done
				mu.Unlock()

				if onProgress != nil {
					onProgress(ProgressUpdate{Done: d, Total: total, Current: item.Repo.Name, Line: line})
				}
			}
		}()
	}
	wg.Wait()
	return res, ctx.Err()
}

func (b *RealBackend) SyncGroups(ctx context.Context, scope ScopeFilter, onProgress ProgressCallback) (BatchResult, error) {
	res := BatchResult{Action: "sync"}
	b.mu.RLock()
	cfg := b.cfg
	cfgPath := b.configPath
	b.mu.RUnlock()

	if cfg == nil || cfgPath == "" {
		return res, fmt.Errorf("sync requires a .grepom.yml configuration file")
	}

	var groupName, vgroupName, resourceName string
	switch scope.Kind {
	case "group":
		groupName = scope.Name
	case "vgroup":
		vgroupName = scope.Name
	case "resource":
		resourceName = scope.Name
	}

	groupSelection, err := cfg.ResolveGroupSelection(groupName, vgroupName)
	if err != nil {
		return res, err
	}

	var groupsToProcess []config.Group
	for _, g := range cfg.Groups {
		if !cfg.GroupInSelection(g.Name, groupSelection) {
			continue
		}
		if resourceName != "" && g.Resource != resourceName {
			continue
		}
		if g.Resource == "" || !g.IsEnabled() {
			continue
		}
		if rCfg, ok := cfg.Resources[g.Resource]; ok && !rCfg.IsEnabled() {
			continue
		}
		groupsToProcess = append(groupsToProcess, g)
	}

	if len(groupsToProcess) == 0 {
		res.Lines = append(res.Lines, "No enabled groups matched the current scope.")
		return res, nil
	}

	total := len(groupsToProcess)
	for i, g := range groupsToProcess {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if onProgress != nil {
			onProgress(ProgressUpdate{Done: i, Total: total, Current: g.Name})
		}

		rCfg, ok := cfg.Resources[g.Resource]
		if !ok {
			res.Failed++
			res.Lines = append(res.Lines, fmt.Sprintf("✗ group %q: resource %q not found", g.Name, g.Resource))
			continue
		}
		p, err := provider.Get(rCfg.Provider)
		if err != nil {
			res.Failed++
			res.Lines = append(res.Lines, fmt.Sprintf("✗ group %q: %v", g.Name, err))
			continue
		}
		resolvedToken, err := rCfg.ResolvedToken()
		if err != nil {
			res.Failed++
			res.Lines = append(res.Lines, fmt.Sprintf("✗ group %q (resource %q): %v", g.Name, g.Resource, err))
			continue
		}

		params := provider.ListReposParams{
			ServerURL:      rCfg.APIURL(),
			Token:          resolvedToken,
			OrganizationID: rCfg.OrganizationID,
		}
		if rCfg.Provider == "github" {
			params.Orgs = []string{g.Path}
		} else {
			params.Groups = []provider.GroupQuery{{Path: g.Path, Recursive: g.Recursive}}
		}

		repos, err := p.ListRepos(ctx, params)
		if err != nil && rCfg.Scheme() == "" && isNetConnError(err) {
			params.ServerURL = strings.Replace(params.ServerURL, "https://", "http://", 1)
			repos, err = p.ListRepos(ctx, params)
		}
		if err != nil {
			res.Failed++
			res.Lines = append(res.Lines, fmt.Sprintf("✗ group %q: %v", g.Name, err))
			continue
		}

		res.Discovered += len(repos)
		var newGroupRepos []config.GroupRepo
		for _, r := range repos {
			if g.Path != "" && r.Path != "" && !config.RepoPathMatchesGroup(r.Path, g.Path) {
				continue
			}
			if repo.IsExcluded(g.ExcludeRepos, r.Name, r.Path) {
				continue
			}
			dup := false
			for _, existing := range newGroupRepos {
				if existing.URL == r.CloneURL {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			newGroupRepos = append(newGroupRepos, config.GroupRepo{
				Name: r.Name,
				URL:  r.CloneURL,
				Path: r.Path,
			})
		}

		added := 0
		if len(newGroupRepos) > 0 {
			added, err = config.SyncGroupRepos(cfgPath, g.Name, newGroupRepos)
			if err != nil {
				res.Failed++
				res.Lines = append(res.Lines, fmt.Sprintf("✗ group %q: save failed: %v", g.Name, err))
				continue
			}
		}
		res.Succeeded++
		res.NewAdded += added
		line := fmt.Sprintf("✓ group %q: %d discovered, %d new", g.Name, len(repos), added)
		res.Lines = append(res.Lines, line)
		if onProgress != nil {
			onProgress(ProgressUpdate{Done: i + 1, Total: total, Current: g.Name, Line: line})
		}
	}

	return res, nil
}

func (b *RealBackend) resolveGitleaksForTarget(targetDir string) (string, error) {
	b.mu.RLock()
	cfgPath := b.configPath
	cfgDir := b.configDir
	b.mu.RUnlock()

	if cfgPath != "" && cfgDir != "" {
		return scanner.FindWorkspaceConfigInDir(cfgDir), nil
	}
	return scanner.ResolveWorkspaceGitleaksConfig("", b.explicitConfigPath, targetDir)
}

func (b *RealBackend) ScanRepos(ctx context.Context, repos []RepoItem, history bool, strict bool, onProgress ProgressCallback) (*ScanSummary, error) {
	summary := &ScanSummary{History: history}
	var targets []RepoItem
	for _, item := range repos {
		if gitpkg.IsCloned(item.FullPath) {
			targets = append(targets, item)
		}
	}
	if len(targets) == 0 {
		return summary, nil
	}

	gitleaksCfg, err := b.resolveGitleaksForTarget(targets[0].FullPath)
	if err != nil {
		return nil, err
	}
	summary.GitleaksConfig = gitleaksCfg

	s := scanner.NewScanner(scanner.Options{
		GitleaksConfigPath: gitleaksCfg,
		Strict:             strict,
	})

	workers := clampConcurrency(DefaultOpConcurrency, DefaultOpConcurrency)
	if len(targets) < workers {
		workers = len(targets)
	}
	jobs := make(chan RepoItem, len(targets))
	for _, t := range targets {
		jobs <- t
	}
	close(jobs)

	var (
		mu         sync.Mutex
		done       int
		allIgnored []scanner.Ignored
		wg         sync.WaitGroup
	)
	total := len(targets)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				if ctx.Err() != nil {
					return
				}
				if onProgress != nil {
					mu.Lock()
					d := done
					mu.Unlock()
					onProgress(ProgressUpdate{Done: d, Total: total, Current: item.Repo.Name})
				}

				var (
					res *scanner.Result
					err error
				)
				if history {
					res, err = s.ScanGitHistoryResult(ctx, item.FullPath)
				} else {
					res, err = s.ScanDirResult(ctx, item.FullPath)
				}

				mu.Lock()
				done++
				summary.ScannedRepos++
				var line string
				if err != nil {
					errMsg := fmt.Sprintf("%s: %v", item.Repo.Name, err)
					summary.Errors = append(summary.Errors, errMsg)
					line = "✗ " + errMsg
				} else if res != nil {
					for _, f := range res.Findings {
						summary.Findings = append(summary.Findings, ScanFindingView{
							Repo:     item.Repo.Name,
							File:     scanner.TruncatePath(f.File, 48),
							Line:     f.Line,
							RuleID:   f.RuleID,
							Severity: f.Severity,
							Masked:   scanner.MaskSecret(f.Secret),
						})
					}
					allIgnored = append(allIgnored, res.Ignored...)
					line = fmt.Sprintf("✓ %s: %d finding(s), %d ignored", item.Repo.Name, len(res.Findings), len(res.Ignored))
				}
				d := done
				mu.Unlock()

				if onProgress != nil {
					onProgress(ProgressUpdate{Done: d, Total: total, Current: item.Repo.Name, Line: line})
				}
			}
		}()
	}
	wg.Wait()

	sort.Slice(summary.Findings, func(i, j int) bool {
		if summary.Findings[i].Repo != summary.Findings[j].Repo {
			return summary.Findings[i].Repo < summary.Findings[j].Repo
		}
		if summary.Findings[i].File != summary.Findings[j].File {
			return summary.Findings[i].File < summary.Findings[j].File
		}
		return summary.Findings[i].Line < summary.Findings[j].Line
	})
	summary.IgnoredCount = len(allIgnored)
	summary.IgnoredSummary = formatIgnoredSummary(allIgnored)
	return summary, ctx.Err()
}

func formatIgnoredSummary(ignored []scanner.Ignored) string {
	if len(ignored) == 0 {
		return ""
	}
	counts := make(map[scanner.IgnoreReason]int)
	for _, item := range ignored {
		counts[item.Reason]++
	}
	reasons := make([]scanner.IgnoreReason, 0, len(counts))
	for r := range counts {
		reasons = append(reasons, r)
	}
	sort.Slice(reasons, func(i, j int) bool {
		if counts[reasons[i]] != counts[reasons[j]] {
			return counts[reasons[i]] > counts[reasons[j]]
		}
		return reasons[i] < reasons[j]
	})
	parts := make([]string, len(reasons))
	for i, r := range reasons {
		parts[i] = fmt.Sprintf("%d %s", counts[r], r)
	}
	return strings.Join(parts, ", ")
}

func (b *RealBackend) SafePush(ctx context.Context, repoItem RepoItem, forceSecrets bool) (*PushResult, error) {
	if !gitpkg.IsCloned(repoItem.FullPath) {
		return nil, fmt.Errorf("repo %q is not cloned", repoItem.Repo.Name)
	}
	scanSum, err := b.ScanRepos(ctx, []RepoItem{repoItem}, false, false, nil)
	if err != nil {
		return nil, fmt.Errorf("pre-push scan failed: %w", err)
	}
	if len(scanSum.Findings) > 0 && !forceSecrets {
		return &PushResult{
			RepoName:         repoItem.Repo.Name,
			BlockedBySecrets: true,
			Scan:             scanSum,
		}, nil
	}

	out, err := gitpkg.PushWithOutput(repoItem.FullPath)
	if err != nil {
		return &PushResult{
			RepoName: repoItem.Repo.Name,
			Forced:   forceSecrets && len(scanSum.Findings) > 0,
			Scan:     scanSum,
			Output:   out,
		}, err
	}
	return &PushResult{
		RepoName: repoItem.Repo.Name,
		Forced:   forceSecrets && len(scanSum.Findings) > 0,
		Scan:     scanSum,
		Output:   out,
	}, nil
}

func (b *RealBackend) detectRemoteProvider(remoteURL string) (providerName, serverURL, token, orgID string, err error) {
	host := extractRemoteHost(remoteURL)
	b.mu.RLock()
	cfg := b.cfg
	b.mu.RUnlock()

	if cfg != nil {
		for name, res := range cfg.Resources {
			if res.URL == host {
				resolved, tokenErr := res.ResolvedToken()
				if tokenErr != nil {
					return "", "", "", "", fmt.Errorf("resource %q: %w", name, tokenErr)
				}
				return res.Provider, res.APIURL(), resolved, res.OrganizationID, nil
			}
		}
	}

	switch host {
	case "github.com":
		return "github", "https://github.com", os.Getenv("GREPOM_GITHUB_TOKEN"), "", nil
	case "gitlab.com":
		return "gitlab", "https://gitlab.com", os.Getenv("GREPOM_GITLAB_TOKEN"), "", nil
	case "codeup.aliyun.com":
		return "codeup", "https://codeup.aliyun.com", os.Getenv("GREPOM_CODEUP_TOKEN"), "", nil
	}
	return "", "", "", "", fmt.Errorf("cannot determine provider for host %q", host)
}

func (b *RealBackend) PrepareMR(_ context.Context, repoItem RepoItem) (*MRDraft, error) {
	if !gitpkg.IsCloned(repoItem.FullPath) {
		return nil, fmt.Errorf("repo %q is not cloned", repoItem.Repo.Name)
	}
	curBranch, err := gitpkg.GetCurrentBranch(repoItem.FullPath)
	if err != nil {
		return nil, err
	}
	targetBranch, err := gitpkg.GetDefaultBranch(repoItem.FullPath)
	if err != nil {
		if gitBranchExists(repoItem.FullPath, "main") {
			targetBranch = "main"
		} else if gitBranchExists(repoItem.FullPath, "master") {
			targetBranch = "master"
		}
	}
	remoteURL, err := gitpkg.GetRemoteURL(repoItem.FullPath, "origin")
	if err != nil {
		return nil, err
	}
	provName, serverURL, token, orgID, err := b.detectRemoteProvider(remoteURL)
	if err != nil {
		return nil, err
	}
	remotePath := repo.ExtractRemotePath(remoteURL)
	if remotePath == "" {
		return nil, fmt.Errorf("cannot extract remote repository path from %s", remoteURL)
	}

	var title, body string
	if tip, tipErr := gitpkg.BranchTip(repoItem.FullPath, curBranch); tipErr == nil {
		if msg, msgErr := gitpkg.GetCommitMessage(repoItem.FullPath, tip); msgErr == nil {
			parts := strings.SplitN(msg, "\n", 2)
			title = strings.TrimSpace(parts[0])
			if len(parts) > 1 {
				body = strings.TrimSpace(parts[1])
			}
		}
	}
	hasUnpushed, unpushedCount, _ := gitpkg.HasUnpushedCommits(repoItem.FullPath, curBranch)

	hint := ""
	if curBranch == targetBranch {
		hint = fmt.Sprintf("Source and target branch are both %q; change target or switch branch.", curBranch)
	}
	return &MRDraft{
		RepoPath:       repoItem.FullPath,
		RepoName:       repoItem.Repo.Name,
		ProviderName:   provName,
		ServerURL:      serverURL,
		RemotePath:     remotePath,
		Token:          token,
		OrganizationID: orgID,
		SourceBranch:   curBranch,
		TargetBranch:   targetBranch,
		Title:          title,
		Body:           body,
		HasUnpushed:    hasUnpushed,
		UnpushedCount:  unpushedCount,
		ErrorHint:      hint,
	}, nil
}

func (b *RealBackend) CreateMR(ctx context.Context, req CreateMRRequest) (*CreateMRResult, error) {
	d := req.Draft
	target := strings.TrimSpace(req.Target)
	if target == "" {
		target = d.TargetBranch
	}
	if d.SourceBranch == target {
		return nil, fmt.Errorf("source branch and target branch are the same (%q)", d.SourceBranch)
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = d.Title
	}
	if title == "" {
		return nil, fmt.Errorf("MR/PR title is required")
	}

	if d.ProviderName == "codeup" && d.OrganizationID == "" && !req.WebMode {
		return nil, fmt.Errorf("codeup requires organization_id in .grepom.yml or use web mode")
	}

	mrProv, err := mergerequest.Get(d.ProviderName)
	if err != nil {
		return nil, err
	}

	label := "MR"
	if d.ProviderName == "github" {
		label = "PR"
	}

	if req.WebMode {
		webURL := mrProv.BuildWebURL(mergerequest.WebURLParams{
			ServerURL:    d.ServerURL,
			RepoPath:     d.RemotePath,
			SourceBranch: d.SourceBranch,
			TargetBranch: target,
			Title:        title,
			Draft:        req.DraftMode,
		})
		_ = openURLInBrowser(webURL)
		return &CreateMRResult{
			Label:     label,
			Title:     title,
			URL:       webURL,
			OpenedWeb: true,
		}, nil
	}

	if req.PushFirst {
		if _, err := gitpkg.PushBranchWithOutput(d.RepoPath, d.SourceBranch); err != nil {
			return nil, fmt.Errorf("push branch before MR failed: %w", err)
		}
	}

	mr, err := mrProv.CreateMergeRequest(ctx, mergerequest.CreateMergeRequestParams{
		ServerURL:      d.ServerURL,
		Token:          d.Token,
		RepoPath:       d.RemotePath,
		OrganizationID: d.OrganizationID,
		Title:          title,
		Description:    req.Body,
		SourceBranch:   d.SourceBranch,
		TargetBranch:   target,
		Draft:          req.DraftMode,
	})
	if err != nil {
		return nil, err
	}
	return &CreateMRResult{
		Label:         label,
		Number:        mr.Number,
		Title:         mr.Title,
		URL:           mr.URL,
		AlreadyExists: mr.AlreadyExists,
	}, nil
}

func (b *RealBackend) resolvePipelineTarget(repoItem RepoItem) (cicd.PipelineProvider, string, string, string, string, error) {
	b.mu.RLock()
	cfg := b.cfg
	b.mu.RUnlock()

	if cfg != nil && repoItem.Repo.Resource != "" {
		res, ok := cfg.Resources[repoItem.Repo.Resource]
		if !ok {
			return nil, "", "", "", "", fmt.Errorf("resource %q not found", repoItem.Repo.Resource)
		}
		remotePath := repo.ExtractRemotePath(repoItem.Repo.CloneURL)
		if remotePath == "" {
			remotePath = repo.ExtractRemotePath(repoItem.Repo.SSHURL)
		}
		if remotePath == "" {
			return nil, "", "", "", "", fmt.Errorf("cannot determine remote path for %q", repoItem.Repo.Name)
		}
		prov, err := cicd.Get(res.Provider)
		if err != nil {
			return nil, "", "", "", "", err
		}
		token, err := res.ResolvedToken()
		if err != nil {
			return nil, "", "", "", "", fmt.Errorf("resource %q: %w", repoItem.Repo.Resource, err)
		}
		return prov, res.APIURL(), remotePath, token, res.OrganizationID, nil
	}

	// Fallback: inspect local git remote URL
	if !gitpkg.IsCloned(repoItem.FullPath) {
		return nil, "", "", "", "", fmt.Errorf("repo %q has no resource binding and is not cloned", repoItem.Repo.Name)
	}
	remoteURL, err := gitpkg.GetRemoteURL(repoItem.FullPath, "origin")
	if err != nil {
		return nil, "", "", "", "", err
	}
	provName, serverURL, token, orgID, err := b.detectRemoteProvider(remoteURL)
	if err != nil {
		return nil, "", "", "", "", err
	}
	prov, err := cicd.Get(provName)
	if err != nil {
		return nil, "", "", "", "", err
	}
	remotePath := repo.ExtractRemotePath(remoteURL)
	return prov, serverURL, remotePath, token, orgID, nil
}

func (b *RealBackend) ListPipelines(ctx context.Context, repoItem RepoItem, limit int) ([]cicd.Pipeline, error) {
	if limit <= 0 {
		limit = 10
	}
	prov, serverURL, remotePath, token, orgID, err := b.resolvePipelineTarget(repoItem)
	if err != nil {
		return nil, err
	}
	return prov.ListPipelines(ctx, cicd.ListPipelinesParams{
		ServerURL:      serverURL,
		Token:          token,
		RepoPath:       remotePath,
		Limit:          limit,
		OrganizationID: orgID,
	})
}

func (b *RealBackend) GetPipeline(ctx context.Context, repoItem RepoItem, pipelineID int) (*cicd.Pipeline, error) {
	prov, serverURL, remotePath, token, orgID, err := b.resolvePipelineTarget(repoItem)
	if err != nil {
		return nil, err
	}
	return prov.GetPipeline(ctx, cicd.GetPipelineParams{
		ServerURL:      serverURL,
		Token:          token,
		RepoPath:       remotePath,
		PipelineID:     pipelineID,
		OrganizationID: orgID,
	})
}

func (b *RealBackend) PreviewTag(_ context.Context, repoItem RepoItem, testVersion bool) (*TagPreview, error) {
	if !gitpkg.IsCloned(repoItem.FullPath) {
		return nil, fmt.Errorf("repo %q is not cloned", repoItem.Repo.Name)
	}
	preview := &TagPreview{
		RepoPath:    repoItem.FullPath,
		RepoName:    repoItem.Repo.Name,
		TestVersion: testVersion,
	}
	if err := gitpkg.FetchTags(repoItem.FullPath); err != nil {
		preview.FetchWarn = fmt.Sprintf("fetch tags warning: %v", err)
	}
	vTags, err := gitpkg.ListTagsByTime(repoItem.FullPath, "v*")
	if err != nil {
		return nil, err
	}
	var major, minor, patch int
	if len(vTags) > 0 {
		preview.LatestVTag = vTags[0]
		_, digits, parseErr := gitpkg.ParseVersion(vTags[0])
		if parseErr != nil {
			return nil, fmt.Errorf("parse latest tag %q: %w", vTags[0], parseErr)
		}
		norm := gitpkg.NormalizeDigits(digits, 3)
		major, minor, patch = norm[0], norm[1], norm[2]
	}
	major, minor, patch = gitpkg.NextVPatch(major, minor, patch)

	if testVersion {
		iter := 0
		pattern := fmt.Sprintf("t%d.%d.%d.*", major, minor, patch)
		tTags, err := gitpkg.ListTagsByTime(repoItem.FullPath, pattern)
		if err != nil {
			return nil, err
		}
		if len(tTags) > 0 {
			if _, digits, parseErr := gitpkg.ParseVersion(tTags[0]); parseErr == nil && len(digits) >= 4 {
				iter = digits[3] + 1
			}
		}
		candidate := gitpkg.FormatTTag(major, minor, patch, iter)
		for i := 0; i < 10000; i++ {
			exists, err := gitpkg.TagExists(repoItem.FullPath, candidate)
			if err != nil {
				return nil, err
			}
			if !exists {
				break
			}
			iter++
			candidate = gitpkg.FormatTTag(major, minor, patch, iter)
		}
		preview.NextTag = candidate
	} else {
		candidate := gitpkg.FormatVTag(major, minor, patch)
		for i := 0; i < 10000; i++ {
			exists, err := gitpkg.TagExists(repoItem.FullPath, candidate)
			if err != nil {
				return nil, err
			}
			if !exists {
				break
			}
			major, minor, patch = gitpkg.NextVPatch(major, minor, patch)
			candidate = gitpkg.FormatVTag(major, minor, patch)
		}
		preview.NextTag = candidate
	}
	return preview, nil
}

func (b *RealBackend) CreateTag(_ context.Context, req CreateTagRequest) (*CreateTagResult, error) {
	if strings.TrimSpace(req.Tag) == "" {
		return nil, fmt.Errorf("tag name is required")
	}
	if req.Message != "" {
		if err := gitpkg.CreateAnnotatedTag(req.RepoPath, req.Tag, req.Message); err != nil {
			return nil, err
		}
	} else {
		if err := gitpkg.CreateTag(req.RepoPath, req.Tag); err != nil {
			return nil, err
		}
	}
	result := &CreateTagResult{
		Tag:   req.Tag,
		Lines: []string{fmt.Sprintf("✓ created tag %s in %s", req.Tag, req.RepoName)},
	}
	if req.PushRemotes {
		remotes, err := gitpkg.ListRemotes(req.RepoPath)
		if err != nil {
			return result, err
		}
		var failures []string
		for _, r := range remotes {
			r = strings.TrimSpace(r)
			if r == "" {
				continue
			}
			if err := gitpkg.PushTag(req.RepoPath, r, req.Tag); err != nil {
				result.Lines = append(result.Lines, fmt.Sprintf("✗ push %s: %v", r, err))
				failures = append(failures, r)
			} else {
				result.Lines = append(result.Lines, fmt.Sprintf("✓ pushed %s to %s", req.Tag, r))
			}
		}
		if len(failures) > 0 {
			return result, fmt.Errorf("failed pushing tag to remotes: %s", strings.Join(failures, ", "))
		}
		result.Pushed = true
	}
	return result, nil
}

func (b *RealBackend) computePrune(scope ScopeFilter, force bool) (*PruneReport, error) {
	b.mu.RLock()
	cfg := b.cfg
	b.mu.RUnlock()
	if cfg == nil {
		return nil, fmt.Errorf("prune requires a .grepom.yml configuration file")
	}
	filter, err := buildScopeRepoFilter(cfg, scope, true)
	if err != nil {
		return nil, err
	}
	allRepos, err := repo.NewResolver(cfg).ResolveMetadata(filter)
	if err != nil {
		return nil, err
	}

	report := &PruneReport{}
	for _, r := range allRepos {
		if r.DisabledReason != "excluded" {
			continue
		}
		fullPath := repo.FullPath(cfg.Base, r)
		if !gitpkg.IsCloned(fullPath) {
			report.NotCloned++
			report.Entries = append(report.Entries, PruneEntry{
				Name:     r.Name,
				FullPath: fullPath,
				Category: "not_cloned",
			})
			continue
		}
		if force {
			report.Deleted++
			report.Entries = append(report.Entries, PruneEntry{
				Name:     r.Name,
				FullPath: fullPath,
				Category: "safe_delete",
				Reason:   "forced",
			})
			continue
		}
		st := gitpkg.GetStatus(fullPath)
		if !st.Clean {
			report.Skipped++
			report.Entries = append(report.Entries, PruneEntry{
				Name:     r.Name,
				FullPath: fullPath,
				Category: "unsafe_delete",
				Reason:   fmt.Sprintf("dirty (%d files)", st.Dirty),
			})
		} else if st.Ahead > 0 {
			report.Skipped++
			report.Entries = append(report.Entries, PruneEntry{
				Name:     r.Name,
				FullPath: fullPath,
				Category: "unsafe_delete",
				Reason:   fmt.Sprintf("ahead %d commits", st.Ahead),
			})
		} else {
			report.Deleted++
			report.Entries = append(report.Entries, PruneEntry{
				Name:     r.Name,
				FullPath: fullPath,
				Category: "safe_delete",
				Reason:   "clean",
			})
		}
	}
	return report, nil
}

func (b *RealBackend) PreviewPrune(_ context.Context, scope ScopeFilter, force bool) (*PruneReport, error) {
	return b.computePrune(scope, force)
}

func (b *RealBackend) ApplyPrune(_ context.Context, scope ScopeFilter, force bool) (*PruneReport, error) {
	report, err := b.computePrune(scope, force)
	if err != nil {
		return nil, err
	}
	report.Applied = true
	deleted := 0
	for _, e := range report.Entries {
		if e.Category != "safe_delete" {
			continue
		}
		if rmErr := os.RemoveAll(e.FullPath); rmErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", e.Name, rmErr))
		} else {
			deleted++
		}
	}
	report.Deleted = deleted
	return report, nil
}

func (b *RealBackend) computeDedup(scope ScopeFilter) (*DedupReport, error) {
	b.mu.RLock()
	cfg := b.cfg
	b.mu.RUnlock()
	if cfg == nil {
		return nil, fmt.Errorf("dedup requires a .grepom.yml configuration file")
	}
	var groupName, vgroupName string
	switch scope.Kind {
	case "group":
		groupName = scope.Name
	case "vgroup":
		vgroupName = scope.Name
	}
	groupSelection, err := cfg.ResolveGroupSelection(groupName, vgroupName)
	if err != nil {
		return nil, err
	}
	groupsToCheck, err := cfg.FilterGroups(groupName, vgroupName)
	if err != nil {
		return nil, err
	}
	if len(groupSelection) == 0 {
		groupsToCheck = cfg.Groups
	}

	report := &DedupReport{}
	// Step 1: Intra-group URL duplicates
	for _, g := range groupsToCheck {
		seen := make(map[string]bool)
		for _, r := range g.Repos {
			norm := config.NormalizeRepoURL(r.URL)
			if norm == "" {
				continue
			}
			if seen[norm] {
				report.IntraDups = append(report.IntraDups, IntraDupItem{
					Group: g.Name,
					Name:  r.Name,
					URL:   r.URL,
				})
			} else {
				seen[norm] = true
			}
		}
	}

	// Step 2: Cross-group URL warnings
	urlToGroups := make(map[string][]string)
	urlToOrig := make(map[string]string)
	for _, g := range cfg.Groups {
		for _, r := range g.Repos {
			norm := config.NormalizeRepoURL(r.URL)
			if norm == "" {
				continue
			}
			if _, ok := urlToOrig[norm]; !ok {
				urlToOrig[norm] = r.URL
			}
			exists := false
			for _, gn := range urlToGroups[norm] {
				if gn == g.Name {
					exists = true
					break
				}
			}
			if !exists {
				urlToGroups[norm] = append(urlToGroups[norm], g.Name)
			}
		}
	}
	for norm, groups := range urlToGroups {
		if len(groups) <= 1 {
			continue
		}
		if len(groupSelection) > 0 {
			hit := false
			for _, g := range groups {
				if cfg.GroupInSelection(g, groupSelection) {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
		}
		report.CrossDups = append(report.CrossDups, CrossDupItem{
			URL:    urlToOrig[norm],
			Groups: groups,
		})
	}
	sort.Slice(report.CrossDups, func(i, j int) bool {
		return report.CrossDups[i].URL < report.CrossDups[j].URL
	})
	return report, nil
}

func (b *RealBackend) PreviewDedup(_ context.Context, scope ScopeFilter) (*DedupReport, error) {
	return b.computeDedup(scope)
}

func (b *RealBackend) ApplyDedup(_ context.Context, scope ScopeFilter) (*DedupReport, error) {
	report, err := b.computeDedup(scope)
	if err != nil {
		return nil, err
	}
	b.mu.RLock()
	cfgPath := b.configPath
	b.mu.RUnlock()

	report.Applied = true
	seenGroup := make(map[string]bool)
	for _, dup := range report.IntraDups {
		if seenGroup[dup.Group] {
			continue
		}
		seenGroup[dup.Group] = true
		removed, rmErr := config.DedupIntraGroupRepos(cfgPath, dup.Group)
		if rmErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", dup.Group, rmErr))
		} else {
			report.Removed += len(removed)
		}
	}
	return report, nil
}

func (b *RealBackend) InitConfig(configPath, baseDir string) (string, error) {
	target := strings.TrimSpace(configPath)
	if target == "" {
		target = filepath.Join(b.cwd(), ".grepom.yml")
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(b.cwd(), target)
	}
	if err := config.InitConfig(target, strings.TrimSpace(baseDir)); err != nil {
		return "", err
	}
	return target, nil
}

func (b *RealBackend) targetConfigPath() string {
	b.mu.RLock()
	p := b.configPath
	b.mu.RUnlock()
	if p != "" {
		return p
	}
	if b.explicitConfigPath != "" {
		return b.explicitConfigPath
	}
	return filepath.Join(b.cwd(), ".grepom.yml")
}

func (b *RealBackend) AddResource(in AddResourceInput) error {
	name := strings.TrimSpace(in.Name)
	prov := strings.TrimSpace(in.Provider)
	url := strings.TrimSpace(in.URL)
	if name == "" {
		return fmt.Errorf("resource name is required")
	}
	if prov != "gitlab" && prov != "github" && prov != "codeup" && prov != "generic" {
		return fmt.Errorf("unsupported provider %q (use gitlab, github, codeup, or generic)", prov)
	}
	if url == "" {
		return fmt.Errorf("resource URL is required")
	}
	return config.AddResource(b.targetConfigPath(), name, config.Resource{
		Provider: prov,
		URL:      url,
		Token:    strings.TrimSpace(in.Token),
		SSHKey:   strings.TrimSpace(in.SSHKey),
	})
}

func (b *RealBackend) AddGroup(in AddGroupInput) error {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return fmt.Errorf("group name is required")
	}
	path := b.targetConfigPath()
	if cfg, err := config.Load(path); err == nil {
		if in.Resource != "" {
			if _, ok := cfg.Resources[in.Resource]; !ok {
				return fmt.Errorf("resource %q not found", in.Resource)
			}
		}
		for _, g := range cfg.Groups {
			if g.Name == name {
				return fmt.Errorf("group %q already exists", name)
			}
		}
	}
	return config.AddGroup(path, config.Group{
		Name:      name,
		Resource:  strings.TrimSpace(in.Resource),
		Path:      strings.TrimSpace(in.Path),
		LocalPath: strings.TrimSpace(in.LocalPath),
		Recursive: in.Recursive,
	})
}

func (b *RealBackend) AddRepo(in AddRepoInput) error {
	name := strings.TrimSpace(in.Name)
	url := strings.TrimSpace(in.URL)
	if name == "" {
		return fmt.Errorf("repo name is required")
	}
	if url == "" {
		return fmt.Errorf("clone URL is required")
	}
	path := b.targetConfigPath()
	if cfg, err := config.Load(path); err == nil {
		if in.Resource != "" {
			if _, ok := cfg.Resources[in.Resource]; !ok {
				return fmt.Errorf("resource %q not found", in.Resource)
			}
		}
		for _, r := range cfg.Repos {
			if r.Name == name {
				return fmt.Errorf("repo %q already exists", name)
			}
		}
	}
	return config.AddRepo(path, config.Repo{
		Name:      name,
		Resource:  strings.TrimSpace(in.Resource),
		URL:       url,
		LocalPath: strings.TrimSpace(in.LocalPath),
	})
}

func (b *RealBackend) serviceManager() (*service.Manager, error) {
	b.mu.RLock()
	mgr := b.svcMgr
	cfgPath := b.configPath
	cfg := b.cfg
	b.mu.RUnlock()
	if mgr != nil {
		return mgr, nil
	}
	var defs map[string]config.ServiceDef
	if cfg != nil {
		defs = cfg.Services
	}
	mgr, err := service.NewManager(cfgPath, defs)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.svcMgr = mgr
	b.mu.Unlock()
	return mgr, nil
}

func (b *RealBackend) ListServices() ([]ServiceItem, error) {
	mgr, err := b.serviceManager()
	if err != nil {
		return nil, err
	}
	entries, err := mgr.List()
	if err != nil {
		return nil, err
	}
	byName := make(map[string]ServiceItem, len(entries)+len(mgr.Services))
	for _, e := range entries {
		_, configured := mgr.Services[e.Record.Name]
		byName[e.Record.Name] = ServiceItem{
			Name:       e.Record.Name,
			Status:     string(e.Status),
			PID:        e.Record.PID,
			Cwd:        e.Record.Cwd,
			Command:    e.Record.Command,
			LogPath:    e.Record.LogPath,
			Configured: configured,
			InRegistry: true,
		}
	}
	for name, def := range mgr.Services {
		if _, exists := byName[name]; exists {
			continue
		}
		cwd := config.ResolveServiceCwd(mgr.ConfigDir, def.Cwd)
		byName[name] = ServiceItem{
			Name:       name,
			Status:     "stopped",
			Cwd:        cwd,
			Command:    def.Command.String(),
			LogPath:    service.LogPathForService(mgr.StateDir, name),
			Configured: true,
			InRegistry: false,
		}
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	items := make([]ServiceItem, 0, len(names))
	for _, name := range names {
		items = append(items, byName[name])
	}
	return items, nil
}

func (b *RealBackend) StartService(name string) (*service.Record, error) {
	mgr, err := b.serviceManager()
	if err != nil {
		return nil, err
	}
	def, ok := mgr.Services[name]
	if !ok {
		return mgr.Restart(name)
	}
	if def.Command.IsEmpty() {
		return nil, fmt.Errorf("service %q has no command configured", name)
	}
	cwd := config.ResolveServiceCwd(mgr.ConfigDir, def.Cwd)
	return mgr.Run(service.RunOptions{
		Name:    name,
		Cwd:     cwd,
		Command: def.Command,
	})
}

func (b *RealBackend) StopService(name string, force bool) error {
	mgr, err := b.serviceManager()
	if err != nil {
		return err
	}
	return mgr.Kill(name, force)
}

func (b *RealBackend) RestartService(name string) (*service.Record, error) {
	mgr, err := b.serviceManager()
	if err != nil {
		return nil, err
	}
	return mgr.Restart(name)
}

func (b *RealBackend) CleanServices() (int, error) {
	mgr, err := b.serviceManager()
	if err != nil {
		return 0, err
	}
	return mgr.Clean(service.CleanOptions{})
}

func (b *RealBackend) TailServiceLogs(logPath string, lines int) (ServiceLogChunk, error) {
	if logPath == "" {
		return ServiceLogChunk{}, fmt.Errorf("no log file available for this service")
	}
	if lines <= 0 {
		lines = 50
	}
	out, err := service.ReadTailLines(logPath, lines)
	if err != nil {
		return ServiceLogChunk{}, err
	}
	return ServiceLogChunk{
		Lines:  out,
		Offset: service.LogFileSize(logPath),
	}, nil
}

func (b *RealBackend) FollowServiceLogs(logPath string, offset int64) (ServiceLogChunk, error) {
	if logPath == "" {
		return ServiceLogChunk{Offset: offset}, nil
	}
	lines, nextOffset, err := service.ReadLinesFromOffset(logPath, offset)
	if err != nil {
		return ServiceLogChunk{Offset: offset}, err
	}
	return ServiceLogChunk{Lines: lines, Offset: nextOffset}, nil
}

// --- helpers ---

func buildScopeRepoFilter(cfg *config.Config, scope ScopeFilter, includeDisabled bool) (repo.Filter, error) {
	var groupName, vgroupName, resourceName string
	switch scope.Kind {
	case "group":
		groupName = scope.Name
	case "vgroup":
		vgroupName = scope.Name
	case "resource":
		resourceName = scope.Name
	}
	sel, err := cfg.ResolveScopeSelection(groupName, vgroupName)
	if err != nil {
		return repo.Filter{}, err
	}
	filter := repo.Filter{
		Resource:        resourceName,
		IncludeDisabled: includeDisabled,
		RepoNames:       sel.RepoNames,
	}
	if len(sel.Groups) == 1 {
		filter.Group = sel.Groups[0]
	}
	if len(sel.Groups) > 0 {
		filter.Groups = sel.Groups
	}
	return filter, nil
}

func isNetConnError(err error) bool {
	if err == nil {
		return false
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "dial tcp")
}

func extractRemoteHost(remoteURL string) string {
	if strings.HasPrefix(remoteURL, "git@") {
		rest := strings.TrimPrefix(remoteURL, "git@")
		if idx := strings.IndexAny(rest, ":/"); idx >= 0 {
			return rest[:idx]
		}
		return rest
	}
	for _, scheme := range []string{"https://", "http://", "ssh://"} {
		if strings.HasPrefix(remoteURL, scheme) {
			rest := strings.TrimPrefix(remoteURL, scheme)
			if atIdx := strings.Index(rest, "@"); atIdx >= 0 {
				slashIdx := strings.Index(rest, "/")
				if slashIdx < 0 || atIdx < slashIdx {
					rest = rest[atIdx+1:]
				}
			}
			if idx := strings.Index(rest, "/"); idx >= 0 {
				return rest[:idx]
			}
			return rest
		}
	}
	return remoteURL
}

func gitBranchExists(repoDir, branch string) bool {
	cmd := exec.Command("git", "-C", repoDir, "rev-parse", "--verify", branch)
	return cmd.Run() == nil
}

func openURLInBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
