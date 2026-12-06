package scanner

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/fatih/semgroup"
	"github.com/spf13/viper"
	"github.com/zricethezav/gitleaks/v8/cmd/scm"
	"github.com/zricethezav/gitleaks/v8/config"
	"github.com/zricethezav/gitleaks/v8/detect"
	"github.com/zricethezav/gitleaks/v8/report"
	"github.com/zricethezav/gitleaks/v8/sources"
)

//go:embed gitleaks.toml
var defaultConfigData []byte

// Options 配置 Scanner 的行为。
type Options struct {
	// GitleaksConfigPath 是自定义 gitleaks.toml 配置文件路径。
	// 为空时使用内置默认配置(官方默认规则 + 误报放行层,见 gitleaks.toml 头部维护约定)。
	GitleaksConfigPath string
	// MaxTargetMegaBytes 跳过超过此大小（MB）的文件。0 表示不限制。
	MaxTargetMegaBytes int
	// Strict 为 true 时关闭「明显假值」自动过滤，报告 gitleaks 的全部发现项。
	Strict bool
}

// Scanner 封装 gitleaks 检测引擎，提供对仓库进行敏感信息扫描的能力。
type Scanner struct {
	opts Options
}

// NewScanner 创建一个新的 Scanner 实例。
func NewScanner(opts Options) *Scanner {
	return &Scanner{opts: opts}
}

// Result 是一次扫描的完整结果。
type Result struct {
	// Findings 是需要报告的发现项。
	Findings []Finding
	// Ignored 是被判定为明显假值而移出报告的发现项，仅供审计；Options.Strict 下恒为空。
	Ignored []Ignored
}

// Ignored 是一条被自动过滤移出报告的发现项。
type Ignored struct {
	Finding
	// Reason 说明该值为何被判定为假值。
	Reason IgnoreReason `json:"ignored_reason"`
}

// loadConfig 加载 gitleaks 配置。
// 如果指定了自定义配置路径则加载该文件，否则使用:
//
//	官方默认规则 + 内置误报放行层(gitleaks.toml)。
//
// 两条路径都不进入 gitleaks 的 extend 流程:它会推进包级且只增不回退的 extendDepth
// 并使用包级 viper,而 runScanWithConfig 会为每个仓并行调用本函数,同进程第二次
// Translate 起丢 targetRules 放行、第三次起规则集为空并静默报干净。
func (s *Scanner) loadConfig() (config.Config, error) {
	if s.opts.GitleaksConfigPath != "" {
		v := viper.New()
		v.SetConfigFile(s.opts.GitleaksConfigPath)
		if err := v.ReadInConfig(); err != nil {
			return config.Config{}, fmt.Errorf("failed to read gitleaks config: %w", err)
		}
		return parseViperConfig(v)
	}

	base, err := defaultViperConfig()
	if err != nil {
		return config.Config{}, fmt.Errorf("failed to load default gitleaks config: %w", err)
	}
	cfg, err := base.Translate()
	if err != nil {
		return config.Config{}, fmt.Errorf("failed to load default gitleaks config: %w", err)
	}

	// 内置放行层只取 allowlists 部分。文件里的 [extend] useDefault 是给独立
	// gitleaks 直接使用该文件时准备的；此处必须清空 Extend，不让 Translate 进入
	// gitleaks 的 extend 流程（默认规则已由上方提供）。
	v := viper.New()
	v.SetConfigType("toml")
	if err := v.ReadConfig(bytes.NewReader(defaultConfigData)); err != nil {
		return config.Config{}, fmt.Errorf("failed to parse embedded gitleaks config: %w", err)
	}
	var vc config.ViperConfig
	if err := v.Unmarshal(&vc); err != nil {
		return config.Config{}, fmt.Errorf("failed to parse gitleaks config: %w", err)
	}
	vc.Extend = config.Extend{}
	extra, err := vc.Translate()
	if err != nil {
		return config.Config{}, fmt.Errorf("failed to translate gitleaks config: %w", err)
	}
	cfg.Allowlists = append(cfg.Allowlists, extra.Allowlists...)
	return cfg, nil
}

// parseViperConfig 将 viper 配置翻译为 gitleaks config.Config。
// [extend] 不交给 gitleaks 处理:先由 resolveExtend 展开成不含 extend 的配置,
// 再经唯一一次 Translate 完成规则校验与 targetRules 放行填充,gitleaks 的包级
// extendDepth 因此恒为 0。
func parseViperConfig(v *viper.Viper) (config.Config, error) {
	var vc config.ViperConfig
	if err := v.Unmarshal(&vc); err != nil {
		return config.Config{}, fmt.Errorf("failed to parse gitleaks config: %w", err)
	}
	extend := vc.Extend
	merged, err := resolveExtend(&vc, filepath.Dir(v.ConfigFileUsed()), nil)
	if err != nil {
		return config.Config{}, err
	}
	merged.Extend = config.Extend{}
	cfg, err := merged.Translate()
	if err != nil {
		return config.Config{}, fmt.Errorf("failed to translate gitleaks config: %w", err)
	}
	cfg.Extend = extend
	return cfg, nil
}

// defaultViperConfig 解析 gitleaks 内置的默认规则。不用 detect.NewDetectorDefaultConfig:
// 它走 gitleaks 的包级 viper,并发调用有数据竞争。
func defaultViperConfig() (*config.ViperConfig, error) {
	v := viper.New()
	v.SetConfigType("toml")
	if err := v.ReadConfig(strings.NewReader(config.DefaultConfig)); err != nil {
		return nil, fmt.Errorf("failed to read gitleaks default config: %w", err)
	}
	var vc config.ViperConfig
	if err := v.Unmarshal(&vc); err != nil {
		return nil, fmt.Errorf("failed to parse gitleaks default config: %w", err)
	}
	return &vc, nil
}

// readViperConfig 读取一个 gitleaks 配置文件,使用独立的 viper 实例。
func readViperConfig(path string) (*config.ViperConfig, error) {
	v := viper.New()
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("failed to read gitleaks config %s: %w", path, err)
	}
	var vc config.ViperConfig
	if err := v.Unmarshal(&vc); err != nil {
		return nil, fmt.Errorf("failed to parse gitleaks config %s: %w", path, err)
	}
	return &vc, nil
}

// resolveExtend 把带 [extend] 的配置展开成不含 extend 的配置,语义对齐 gitleaks 的
// extendDefault / extendPath / Config.extend,但不经过它的包级 extendDepth 与 viper。
// dir 是 vc 所在目录,相对的 extend.path 以它为基准(gitleaks 以进程工作目录为基准,
// 但 grepom 的工作区配置常位于被扫仓库的上级目录,按工作目录会在仓内执行时找不到);
// chain 是当前链上已解析过的文件,用来发现循环引用。不含 [extend] 时原样返回。
func resolveExtend(vc *config.ViperConfig, dir string, chain []string) (*config.ViperConfig, error) {
	ext := vc.Extend
	var (
		base *config.ViperConfig
		err  error
	)
	switch {
	case ext.UseDefault && ext.Path != "":
		return nil, errors.New("unable to load config due to extend.path and extend.useDefault being set")
	case ext.UseDefault:
		if base, err = defaultViperConfig(); err != nil {
			return nil, err
		}
	case ext.Path != "":
		path := ext.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		path = filepath.Clean(path)
		for _, seen := range chain {
			if seen == path {
				return nil, fmt.Errorf("[extend] path cycle detected at %s", path)
			}
		}
		if base, err = readViperConfig(path); err != nil {
			return nil, err
		}
		if base, err = resolveExtend(base, filepath.Dir(path), append(chain, path)); err != nil {
			return nil, err
		}
	case ext.URL != "":
		// gitleaks 的 extendURL 是空实现,只写 url 会得到零规则并静默扫完
		return nil, errors.New("[extend] url is not implemented in gitleaks, use useDefault or path")
	default:
		return vc, nil
	}
	return extendViperConfig(base, vc)
}

// extendViperConfig 把 overlay 叠在 base 上,语义对齐 gitleaks 的 Config.extend:
//   - overlay.Extend.DisabledRules 摘除 base 中的同 ID 规则;
//   - overlay 独有的规则追加;同 ID 规则由 overlay 的非零字段覆盖
//     (Description / Entropy / SecretGroup / Regex / Path),Tags / Keywords /
//     规则放行追加且 base 在前;与 gitleaks 一致,Required 与 SkipReport 沿用 base;
//   - 全局放行 overlay 在前、base 在后,不做合并;
//   - 规则按 ID 排序,对齐 gitleaks 合并后对 OrderedRules 的排序。
//
// base 与 overlay 都是本次调用独占的解析结果,就地修改。
func extendViperConfig(base, overlay *config.ViperConfig) (*config.ViperConfig, error) {
	if overlay.AllowList != nil && len(overlay.Allowlists) > 0 {
		return nil, errors.New("[allowlist] is deprecated, it cannot be used alongside [[allowlists]]")
	}
	disabled := make(map[string]bool, len(overlay.Extend.DisabledRules))
	for _, id := range overlay.Extend.DisabledRules {
		disabled[id] = true
	}
	index := make(map[string]int, len(base.Rules))
	kept := base.Rules[:0]
	for _, r := range base.Rules {
		if disabled[r.ID] {
			continue
		}
		index[r.ID] = len(kept)
		kept = append(kept, r)
	}
	base.Rules = kept

	for i := range overlay.Rules {
		o := &overlay.Rules[i]
		if o.AllowList != nil && len(o.Allowlists) > 0 {
			return nil, fmt.Errorf("%s: [rules.allowlist] is deprecated, it cannot be used alongside [[rules.allowlist]]", o.ID)
		}
		bi, ok := index[o.ID]
		if !ok {
			base.Rules = append(base.Rules, *o)
			continue
		}
		b := &base.Rules[bi]
		if o.Description != "" {
			b.Description = o.Description
		}
		if o.Entropy != 0 {
			b.Entropy = o.Entropy
		}
		if o.SecretGroup != 0 {
			b.SecretGroup = o.SecretGroup
		}
		if o.Regex != "" {
			b.Regex = o.Regex
		}
		if o.Path != "" {
			b.Path = o.Path
		}
		b.Tags = append(b.Tags, o.Tags...)
		b.Keywords = append(b.Keywords, o.Keywords...)

		// 旧式单数 [rules.allowlist] 并入复数形式:Translate 拒绝两者并存,
		// 而合并后 base 与 overlay 的放行必然同处一个规则。
		b.Allowlists = b.Allowlists[:len(b.Allowlists):len(b.Allowlists)]
		if b.AllowList != nil {
			b.Allowlists = append(b.Allowlists, b.AllowList)
		}
		b.Allowlists = append(b.Allowlists, o.Allowlists...)
		if o.AllowList != nil {
			b.Allowlists = append(b.Allowlists, o.AllowList)
		}
		b.AllowList = nil
	}

	allowlists := overlay.Allowlists[:len(overlay.Allowlists):len(overlay.Allowlists)]
	if overlay.AllowList != nil {
		allowlists = append(allowlists, overlay.AllowList)
	}
	allowlists = append(allowlists, base.Allowlists...)
	if base.AllowList != nil {
		allowlists = append(allowlists, base.AllowList)
	}
	base.Allowlists, base.AllowList = allowlists, nil

	base.Title = overlay.Title
	base.Description = overlay.Description
	base.MinVersion = overlay.MinVersion

	// 稳定排序:同 ID 的重复规则保持 overlay 的文件顺序,与 Translate 取后者一致
	sort.SliceStable(base.Rules, func(i, j int) bool { return base.Rules[i].ID < base.Rules[j].ID })
	return base, nil
}

// newDetectorForRepo 为指定仓库创建一个 Detector 实例。
// 它会加载配置、注入 .gitignore 排除规则、加载 .gitleaksignore。
func (s *Scanner) newDetectorForRepo(ctx context.Context, repoPath string) (*detect.Detector, error) {
	cfg, err := s.loadConfig()
	if err != nil {
		return nil, err
	}

	// 注入 .gitignore 排除规则到全局 allowlist
	gitignorePatterns := parseGitignore(repoPath)
	if len(gitignorePatterns) > 0 {
		var pathRegexps []*regexp.Regexp
		for _, p := range gitignorePatterns {
			if re, err := regexp.Compile(p); err == nil {
				pathRegexps = append(pathRegexps, re)
			}
		}
		if len(pathRegexps) > 0 {
			cfg.Allowlists = append(cfg.Allowlists, &config.Allowlist{
				Paths:          pathRegexps,
				MatchCondition: config.AllowlistMatchOr,
			})
		}
	}

	det := detect.NewDetectorContext(ctx, cfg)
	det.Redact = 0 // 不让 gitleaks redact，由 grepom 自行控制脱敏

	if s.opts.MaxTargetMegaBytes > 0 {
		det.MaxTargetMegaBytes = s.opts.MaxTargetMegaBytes
	}

	// 加载 .gitleaksignore
	gitleaksignorePath := filepath.Join(repoPath, ".gitleaksignore")
	if _, err := os.Stat(gitleaksignorePath); err == nil {
		if err := det.AddGitleaksIgnore(gitleaksignorePath); err != nil {
			// 非致命错误，仅记录
			fmt.Fprintf(os.Stderr, "warning: failed to read .gitleaksignore: %v\n", err)
		}
	}

	return det, nil
}

// ScanDir 扫描指定路径的工作区文件，返回需要报告的敏感信息发现项。
// 明显假值（占位符、带假值证据的测试值）默认被过滤；需要审计过滤明细时用 ScanDirResult。
func (s *Scanner) ScanDir(ctx context.Context, repoPath string) ([]Finding, error) {
	res, err := s.ScanDirResult(ctx, repoPath)
	if err != nil {
		return nil, err
	}
	return res.Findings, nil
}

// ScanDirResult 扫描指定路径的工作区文件，返回报告项与被自动过滤的发现项。
func (s *Scanner) ScanDirResult(ctx context.Context, repoPath string) (*Result, error) {
	det, err := s.newDetectorForRepo(ctx, repoPath)
	if err != nil {
		return nil, err
	}

	sema := semgroup.NewGroup(ctx, 40)

	files := &repoFilesSource{
		root:        repoPath,
		cfg:         &det.Config,
		sema:        sema,
		maxFileSize: s.opts.MaxTargetMegaBytes * 1_000_000,
	}

	findings, err := det.DetectSource(ctx, files)
	if err != nil {
		return nil, fmt.Errorf("failed to scan workspace: %w", err)
	}

	return convertFindings(findings, "", s.opts.Strict), nil
}

// ScanGitHistory 扫描指定仓库的 git 历史（所有分支的所有提交），返回需要报告的敏感信息发现项。
// 明显假值默认被过滤；需要审计过滤明细时用 ScanGitHistoryResult。
func (s *Scanner) ScanGitHistory(ctx context.Context, repoPath string) ([]Finding, error) {
	res, err := s.ScanGitHistoryResult(ctx, repoPath)
	if err != nil {
		return nil, err
	}
	return res.Findings, nil
}

// ScanGitHistoryResult 扫描指定仓库的 git 历史，返回报告项与被自动过滤的发现项。
func (s *Scanner) ScanGitHistoryResult(ctx context.Context, repoPath string) (*Result, error) {
	det, err := s.newDetectorForRepo(ctx, repoPath)
	if err != nil {
		return nil, err
	}

	gitCmd, err := sources.NewGitLogCmdContext(ctx, repoPath, "")
	if err != nil {
		return nil, fmt.Errorf("failed to start git log command: %w", err)
	}

	gitSource := &sources.Git{
		Cmd:    gitCmd,
		Config: &det.Config,
		Remote: sources.NewRemoteInfoContext(ctx, scm.NoPlatform, repoPath),
		Sema:   semgroup.NewGroup(ctx, 40),
	}

	findings, err := det.DetectSource(ctx, gitSource)
	if err != nil {
		return nil, fmt.Errorf("failed to scan git history: %w", err)
	}

	return convertFindings(findings, "", s.opts.Strict), nil
}

// convertFindings 将 gitleaks 的 report.Finding 列表转换为 grepom 的 scanner.Finding 列表，
// 并按「明显假值」规则分流为报告项与忽略项。
func convertFindings(findings []report.Finding, repoName string, strict bool) *Result {
	res := &Result{Findings: make([]Finding, 0, len(findings))}
	for _, f := range findings {
		finding := Finding{
			Repo:        repoName,
			File:        f.File,
			Line:        f.StartLine,
			RuleID:      f.RuleID,
			Description: f.Description,
			Secret:      f.Secret,
			Severity:    severityFromTags(f.Tags),
			Commit:      f.Commit,
			Fingerprint: f.Fingerprint,
		}
		if !strict {
			if reason, fake := Classify(f.Secret, f.File, f.RuleID); fake {
				res.Ignored = append(res.Ignored, Ignored{Finding: finding, Reason: reason})
				continue
			}
		}
		res.Findings = append(res.Findings, finding)
	}
	return res
}

// severityFromTags 根据规则的 tags 推断严重程度。
// gitleaks 默认规则带有 key、token、file 等标签，
// 我们根据标签中的关键词映射严重程度。
func severityFromTags(tags []string) Severity {
	for _, tag := range tags {
		t := strings.ToLower(tag)
		switch {
		case strings.Contains(t, "key"):
			return SeverityCritical
		case strings.Contains(t, "token"):
			return SeverityHigh
		case strings.Contains(t, "secret"):
			return SeverityHigh
		case strings.Contains(t, "password"):
			return SeverityHigh
		case strings.Contains(t, "credential"):
			return SeverityHigh
		}
	}
	return SeverityMedium
}

// parseGitignore 读取仓库根目录下的 .gitignore 文件，
// 将每行转换为可用于 gitleaks allowlist 的正则表达式模式。
// 如果文件不存在或为空，返回 nil。
func parseGitignore(repoPath string) []string {
	gitignorePath := filepath.Join(repoPath, ".gitignore")
	data, err := os.ReadFile(gitignorePath)
	if err != nil {
		return nil
	}

	var patterns []string
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// 跳过空行和注释
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// 转换 .gitignore 模式为正则
		re := gitignoreToRegex(line)
		if re != "" {
			patterns = append(patterns, re)
		}
	}
	return patterns
}

// gitignoreToRegex 将单个 .gitignore 模式转换为正则表达式。
// 这是一个简化实现，覆盖最常见的 .gitignore 模式。
func gitignoreToRegex(pattern string) string {
	// 去掉前导的 !
	if strings.HasPrefix(pattern, "!") {
		return "" // 忽略 "取反" 模式，不做特殊处理
	}

	p := pattern

	// 目录模式：以 / 结尾
	isDir := strings.HasSuffix(p, "/")
	if isDir {
		p = strings.TrimSuffix(p, "/")
	}

	// 处理前导 /
	if strings.HasPrefix(p, "/") {
		p = "^" + regexp.QuoteMeta(p[1:])
	} else {
		// 没有前导 / 的模式可以匹配任意层级
		p = "(.*/)?" + regexp.QuoteMeta(p)
	}

	// 处理 ** 通配符（先替换 ** 再替换 *）
	p = strings.ReplaceAll(p, regexp.QuoteMeta("**"), ".*")
	p = strings.ReplaceAll(p, regexp.QuoteMeta("*"), "[^/]*")
	p = strings.ReplaceAll(p, regexp.QuoteMeta("?"), "[^/]")

	if isDir {
		p = p + "/.*"
	} else {
		p = p + "($|/.*)"
	}

	// 尝试编译验证
	if _, err := regexp.Compile(p); err != nil {
		return ""
	}
	return p
}
