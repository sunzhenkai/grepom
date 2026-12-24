package repo

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/wii/grepom/config"
	"github.com/wii/grepom/provider"
)

// Filter defines criteria for filtering repos.
type Filter struct {
	Name            string
	Group           string   // single group name (backward compatible)
	Groups          []string // multiple group names
	RepoNames       []string // standalone repo names (from virtual_groups.repos)
	Resource        string   // resource name
	IncludeDisabled bool     // when true, include disabled/excluded repos in results
}

func matchesGroupFilter(groupName string, filter Filter) bool {
	if len(filter.Groups) > 0 {
		for _, g := range filter.Groups {
			if g == groupName {
				return true
			}
		}
		return false
	}
	if filter.Group != "" {
		return groupName == filter.Group
	}
	return true
}

func matchesRepoNameFilter(repoName string, filter Filter) bool {
	if len(filter.RepoNames) == 0 {
		return false
	}
	for _, name := range filter.RepoNames {
		if name == repoName {
			return true
		}
	}
	return false
}

// matchesScopeFilter matches group membership and/or standalone repo names.
// When Groups/Group and RepoNames are both set, a repo matches if either condition holds.
// When only RepoNames is set, only standalone repos (empty GroupName) in that list match.
func matchesScopeFilter(r provider.Repo, filter Filter) bool {
	hasGroupFilter := filter.Group != "" || len(filter.Groups) > 0
	hasRepoFilter := len(filter.RepoNames) > 0

	if !hasGroupFilter && !hasRepoFilter {
		return true
	}

	matchGroup := hasGroupFilter && matchesGroupFilter(r.GroupName, filter)
	matchRepo := hasRepoFilter && r.GroupName == "" && matchesRepoNameFilter(r.Name, filter)

	if hasGroupFilter && hasRepoFilter {
		return matchGroup || matchRepo
	}
	if hasGroupFilter {
		return matchGroup
	}
	return matchRepo
}

// Resolver builds a list of provider.Repo from the config.
type Resolver struct {
	cfg *config.Config
}

func NewResolver(cfg *config.Config) *Resolver {
	return &Resolver{cfg: cfg}
}

// resolveInternal builds the full repo list from all groups and standalone repos,
// setting DisabledReason for each repo that should be excluded.
// Token environment variable placeholders are kept unresolved here; they are
// resolved lazily by resolveRepoTokens after filtering, so only repos that will
// actually be used require their environment variables to be set.
func (r *Resolver) resolveInternal() ([]provider.Repo, error) {
	var allRepos []provider.Repo

	for _, g := range r.cfg.Groups {
		var res *config.Resource
		if g.Resource != "" {
			rc, ok := r.cfg.Resources[g.Resource]
			if !ok {
				continue
			}
			res = &rc
		}

		if res != nil {
			// Determine token: group override > resource default
			token := g.Token
			hasGroupToken := g.Token != ""

			// Determine SSHKey: group override > resource default
			sshKey := g.SSHKey
			hasGroupSSHKey := g.SSHKey != ""
			if sshKey == "" {
				sshKey = res.SSHKey
			}

			// Check if resource/group is disabled before resolving token
			resourceDisabled := !res.IsEnabled()
			groupDisabled := !g.IsEnabled()

			// Keep the raw token (possibly a ${ENV_VAR} placeholder); resolution
			// happens lazily after filtering. Disabled repos get no token.
			var rawToken string
			if !resourceDisabled && !groupDisabled {
				if hasGroupToken {
					rawToken = token
				} else {
					rawToken = res.Token
				}
			}

			for _, gr := range g.Repos {
				localPath := config.ResolveGroupRepoPath(r.cfg.Base, g.LocalPath, g.Path, gr.Path)

				pRepo := provider.Repo{
					Name:           gr.Name,
					CloneURL:       res.HTTPSURL(gr.Path),
					SSHURL:         deriveSSHURL(gr.Path, res.URL),
					Path:           localPath,
					Provider:       res.Provider,
					Resource:       g.Resource,
					GroupName:      g.Name,
					Token:          rawToken,
					SSHKey:         sshKey,
					HasGroupToken:  hasGroupToken,
					HasGroupSSHKey: hasGroupSSHKey,
				}

				// Determine exclusion reason (priority: resource > group > deletion_scheduled > exclude_repos)
				if resourceDisabled {
					pRepo.DisabledReason = "disabled"
				} else if groupDisabled {
					pRepo.DisabledReason = "disabled"
				} else if provider.IsDeletionScheduled(gr.Name, gr.Path) {
					pRepo.DisabledReason = "deletion_scheduled"
				} else if IsExcluded(g.ExcludeRepos, gr.Name, gr.Path) {
					pRepo.DisabledReason = "excluded"
				}

				allRepos = append(allRepos, pRepo)
			}
		} else {
			// No resource: use repo's url directly
			for _, gr := range g.Repos {
				localPath := config.ResolveGroupRepoPath(r.cfg.Base, g.LocalPath, g.Path, gr.Path)

				pRepo := provider.Repo{
					Name:      gr.Name,
					CloneURL:  gr.URL,
					SSHURL:    gr.URL,
					Path:      localPath,
					GroupName: g.Name,
				}

				// Check group disabled
				if !g.IsEnabled() {
					pRepo.DisabledReason = "disabled"
				} else if provider.IsDeletionScheduled(gr.Name, gr.Path) {
					pRepo.DisabledReason = "deletion_scheduled"
				} else if IsExcluded(g.ExcludeRepos, gr.Name, gr.Path) {
					pRepo.DisabledReason = "excluded"
				}

				allRepos = append(allRepos, pRepo)
			}
		}
	}

	for _, repo := range r.cfg.Repos {
		localPath := config.ResolveRepoPath(r.cfg.Base, repo.LocalPath)

		if repo.Resource != "" {
			res, ok := r.cfg.Resources[repo.Resource]
			if !ok {
				continue
			}

			// Determine token: repo override > resource default
			token := repo.Token
			hasRepoToken := repo.Token != ""

			// Determine SSHKey: repo override > resource default
			sshKey := repo.SSHKey
			hasGroupSSHKey := repo.SSHKey != ""
			if sshKey == "" {
				sshKey = res.SSHKey
			}

			// Check if resource/repo is disabled before resolving token
			resourceDisabled := !res.IsEnabled()
			repoDisabled := !repo.IsEnabled()

			// Keep the raw token (possibly a ${ENV_VAR} placeholder); resolution
			// happens lazily after filtering. Disabled repos get no token.
			var rawToken string
			if !resourceDisabled && !repoDisabled {
				if hasRepoToken {
					rawToken = token
				} else {
					rawToken = res.Token
				}
			}

			urls := ResolveBoundRepoURLs(repo.URL, res)
			repoPath := ExtractRemotePath(repo.URL)

			pRepo := provider.Repo{
				Name:           repo.Name,
				CloneURL:       urls.CloneURL,
				SSHURL:         urls.SSHURL,
				Path:           localPath,
				Provider:       res.Provider,
				Resource:       repo.Resource,
				Token:          rawToken,
				SSHKey:         sshKey,
				HasGroupToken:  hasRepoToken,
				HasGroupSSHKey: hasGroupSSHKey,
				PreferHTTPS:    urls.PreferHTTPS,
			}

			// Determine exclusion reason (priority: resource > repo > deletion_scheduled)
			if resourceDisabled {
				pRepo.DisabledReason = "disabled"
			} else if repoDisabled {
				pRepo.DisabledReason = "disabled"
			} else if provider.IsDeletionScheduled(repo.Name, repoPath) {
				pRepo.DisabledReason = "deletion_scheduled"
			}

			allRepos = append(allRepos, pRepo)
		} else {
			// No resource: use repo's url directly
			pRepo := provider.Repo{
				Name:     repo.Name,
				CloneURL: repo.URL,
				SSHURL:   repo.URL,
				Path:     localPath,
			}

			if !repo.IsEnabled() {
				pRepo.DisabledReason = "disabled"
			} else if provider.IsDeletionScheduled(repo.Name, repo.URL) {
				pRepo.DisabledReason = "deletion_scheduled"
			}

			allRepos = append(allRepos, pRepo)
		}
	}

	return allRepos, nil
}

// IsExcluded checks if a repo should be excluded based on the exclude list.
// Patterns without wildcards are matched against repoName (exact match, backward compatible).
// Patterns with wildcards (*, ?, [) are matched against remotePath using filepath.Match glob.
func IsExcluded(excludeRepos []string, repoName string, remotePath string) bool {
	for _, pattern := range excludeRepos {
		if hasWildcard(pattern) {
			if matched, _ := filepath.Match(pattern, remotePath); matched {
				return true
			}
		} else {
			if pattern == repoName {
				return true
			}
		}
	}
	return false
}

// hasWildcard returns true if the pattern contains glob wildcard characters.
func hasWildcard(pattern string) bool {
	return strings.ContainsAny(pattern, "*?[")
}

// Resolve builds the full repo list, excluding disabled and excluded repos.
func (r *Resolver) Resolve() ([]provider.Repo, error) {
	allRepos, err := r.resolveInternal()
	if err != nil {
		return nil, err
	}

	// Filter out disabled/excluded repos
	var enabled []provider.Repo
	for _, repo := range allRepos {
		if repo.DisabledReason == "" {
			enabled = append(enabled, repo)
		}
	}
	if err := resolveRepoTokens(enabled); err != nil {
		return nil, err
	}
	return enabled, nil
}

// ResolveMetadata builds and filters the repo list without resolving ${ENV_VAR}
// token placeholders. Callers such as the TUI can safely inspect repository metadata
// even when unrelated resource token environment variables are unset, then call
// ResolveRepoToken on demand for remote operations.
func (r *Resolver) ResolveMetadata(filter Filter) ([]provider.Repo, error) {
	allRepos, err := r.resolveInternal()
	if err != nil {
		return nil, err
	}

	if !filter.IncludeDisabled {
		var enabled []provider.Repo
		for _, repo := range allRepos {
			if repo.DisabledReason == "" {
				enabled = append(enabled, repo)
			}
		}
		allRepos = enabled
	}

	return ApplyFilter(allRepos, filter), nil
}

// ResolveAndFilter builds the repo list and applies the given filter.
// When filter.IncludeDisabled is true, disabled/excluded repos are included in results.
// Token placeholders are resolved only for the repos that survive filtering.
func (r *Resolver) ResolveAndFilter(filter Filter) ([]provider.Repo, error) {
	filtered, err := r.ResolveMetadata(filter)
	if err != nil {
		return nil, err
	}
	if err := resolveRepoTokens(filtered); err != nil {
		return nil, err
	}
	return filtered, nil
}

// ResolveRepoToken resolves a single repo's ${ENV_VAR} token placeholder in place.
// Disabled/excluded repos or repos with empty tokens are left untouched.
func ResolveRepoToken(r *provider.Repo) error {
	if r == nil || r.DisabledReason != "" || r.Token == "" {
		return nil
	}
	resolved, err := config.ResolveToken(r.Token)
	if err != nil {
		if r.GroupName != "" {
			return fmt.Errorf("group %q (resource %q): %w", r.GroupName, r.Resource, err)
		}
		return fmt.Errorf("repo %q (resource %q): %w", r.Name, r.Resource, err)
	}
	r.Token = resolved
	return nil
}

// resolveRepoTokens resolves ${ENV_VAR} token placeholders in place for the
// given repos. Disabled/excluded repos are skipped. An error is returned only
// when a repo that will actually be used references an unset environment
// variable.
func resolveRepoTokens(repos []provider.Repo) error {
	for i := range repos {
		if err := ResolveRepoToken(&repos[i]); err != nil {
			return err
		}
	}
	return nil
}

// ApplyFilter filters a repo list by name, group, standalone repo names, or resource.
func ApplyFilter(repos []provider.Repo, filter Filter) []provider.Repo {
	var result []provider.Repo

	for _, r := range repos {
		if filter.Name != "" && r.Name != filter.Name {
			continue
		}
		if !matchesScopeFilter(r, filter) {
			continue
		}
		if filter.Resource != "" && r.Resource != filter.Resource {
			continue
		}
		result = append(result, r)
	}

	return result
}

// ApplyExactFirstSearch performs exact-first then substring case-insensitive matching.
// It first tries exact name match; if no results, falls back to substring match.
// Group and resource filters are always applied.
func ApplyExactFirstSearch(repos []provider.Repo, keyword string, filter Filter) []provider.Repo {
	lower := strings.ToLower(keyword)

	// Phase 1: exact match (case-insensitive)
	var exact []provider.Repo
	for _, r := range repos {
		if strings.ToLower(r.Name) == lower {
			if !matchesScopeFilter(r, filter) {
				continue
			}
			if filter.Resource != "" && r.Resource != filter.Resource {
				continue
			}
			exact = append(exact, r)
		}
	}
	if len(exact) > 0 {
		return exact
	}

	// Phase 2: substring match fallback
	return ApplySearchFilter(repos, keyword, filter)
}

// ApplySearchFilter filters repos by case-insensitive substring match on name,
// then applies exact group/resource filters.
func ApplySearchFilter(repos []provider.Repo, keyword string, filter Filter) []provider.Repo {
	keyword = strings.ToLower(keyword)
	var result []provider.Repo

	for _, r := range repos {
		if keyword != "" && !strings.Contains(strings.ToLower(r.Name), keyword) {
			continue
		}
		if !matchesScopeFilter(r, filter) {
			continue
		}
		if filter.Resource != "" && r.Resource != filter.Resource {
			continue
		}
		result = append(result, r)
	}

	return result
}

// FullPath returns the absolute local path for a repo.
// The repo's Path field already contains the full derived path.
func FullPath(base string, r provider.Repo) string {
	return filepath.Clean(r.Path)
}

// deriveSSHURL 从 host:port 和 repo path 推导 SSH URL。
// 格式：git@<host>:<path>.git
func deriveSSHURL(repoPath, host string) string {
	return "git@" + host + ":" + repoPath + ".git"
}

// ExtractRemotePath 从克隆 URL 中提取 repo 远程路径部分。
// 例如 "https://gitlab.com/me/dotfiles.git" → "me/dotfiles"
// "git@gitlab.com:me/dotfiles.git" → "me/dotfiles"
// "ssh://git@gitlab.com/me/dotfiles.git" → "me/dotfiles"
// "me/dotfiles.git" → "me/dotfiles"
func ExtractRemotePath(cloneURL string) string {
	// 去掉 .git 后缀
	path := strings.TrimSuffix(cloneURL, ".git")

	// 处理 https:// 或 http:// 前缀
	for _, scheme := range []string{"https://", "http://"} {
		if strings.HasPrefix(path, scheme) {
			path = strings.TrimPrefix(path, scheme)
			// 取第一个 / 之后的部分（去掉 host:port）
			if idx := strings.Index(path, "/"); idx >= 0 {
				return path[idx+1:]
			}
			return path
		}
	}

	// 处理 ssh://[user@]host[:port]/path
	if strings.HasPrefix(path, "ssh://") {
		rest := strings.TrimPrefix(path, "ssh://")
		if idx := strings.Index(rest, "/"); idx >= 0 {
			return rest[idx+1:]
		}
		return rest
	}

	// 处理 git@host:path 格式
	if strings.HasPrefix(path, "git@") {
		path = strings.TrimPrefix(path, "git@")
		if idx := strings.Index(path, ":"); idx >= 0 {
			return path[idx+1:]
		}
		return path
	}

	// 已经是纯路径格式
	return path
}
