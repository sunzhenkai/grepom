package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/spf13/cobra"
	"github.com/wii/grepom/config"
	"github.com/wii/grepom/git"
	"github.com/wii/grepom/repo"
	"github.com/wii/grepom/scanner"
)

var (
	scanGroup       string
	scanVGroup      string
	scanResource    string
	scanHistory     bool
	scanFormat      string
	scanGitleaksCfg string
	scanOutput      string
	scanPath        string
	scanShowIgnored bool
	scanStrict      bool
)

var scanCmd = &cobra.Command{
	Use:   "scan [name]",
	Short: "Scan repositories for sensitive information",
	Long: `Scan cloned repositories for sensitive information (SSH private keys, API tokens, passwords, AK/SK, etc.) using the gitleaks rules engine.

By default, scans workspace files. Use --history to scan git history (including deleted commits).
Supports --group and --resource flags to filter scan scope.

Obviously-fake values (placeholders such as sk-YOUR_TOKEN, dictionary or sequential test keys) are filtered out by
default and the summary reports how many were ignored. The decision is based on the value alone; file location only
vetoes it. Use --show-ignored to list every ignored finding with its reason, or --strict to disable the filter.

When a .grepom.yml config is used — or found in a parent directory while scanning the current directory or -p/--path —
a gitleaks.toml (or .gitleaks.toml) placed next to it is loaded automatically unless --gitleaks-config is given.
Config files inside the scanned repositories are never loaded. [extend] in the loaded config is merged by
grepom itself (same semantics as gitleaks), so it applies to every repo when several repos are scanned at once.

Use -p/--path to scan an arbitrary directory without needing a config file.
When no config file exists in the current directory, scans the current directory.`,
	Example: `  grepom scan                           # Scan workspace files of all cloned repos
  grepom scan --group frontend          # Scan only the frontend group
  grepom scan --resource work-gl        # Scan only repos under the work-gl resource
  grepom scan web-app                   # Scan only the web-app repo
  grepom scan -p /path/to/project       # Scan a specific directory directly
  grepom scan --history                 # Scan workspace + git history
  grepom scan --format json             # Output in JSON format
  grepom scan --output results.txt      # Output results to file
  grepom scan --gitleaks-config rules.toml  # Use custom rules
  grepom scan --show-ignored            # List findings auto-ignored as obviously fake
  grepom scan --strict                  # Report every finding, disable the obviously-fake filter`,
	Args: cobra.MaximumNArgs(1),
	RunE: runScan,
}

func init() {
	scanCmd.Flags().StringVarP(&scanGroup, "group", "g", "", "filter by group name")
	scanCmd.Flags().StringVarP(&scanVGroup, "vgroup", "V", "", "filter by virtual group name")
	scanCmd.Flags().StringVarP(&scanResource, "resource", "R", "", "filter by resource name")
	scanCmd.Flags().BoolVar(&scanHistory, "history", false, "scan git history (including deleted commits)")
	scanCmd.Flags().StringVarP(&scanFormat, "format", "f", "table", "output format: table, json")
	scanCmd.Flags().StringVar(&scanGitleaksCfg, "gitleaks-config", "", "path to custom gitleaks.toml config file")
	scanCmd.Flags().StringVarP(&scanOutput, "output", "o", "", "write scan results to file")
	scanCmd.Flags().StringVarP(&scanPath, "path", "p", "", "scan a specific directory (ignores config file)")
	scanCmd.Flags().BoolVar(&scanShowIgnored, "show-ignored", false, "list findings auto-ignored as obviously fake, with the reason")
	scanCmd.Flags().BoolVar(&scanStrict, "strict", false, "report every finding and disable the obviously-fake filter")
	rootCmd.AddCommand(scanCmd)
}

func runScan(cmd *cobra.Command, args []string) error {
	// 分支 1: -p 指定了路径 → 直接扫描该路径（仍自动沿父目录查找工作区 gitleaks.toml）
	if scanPath != "" {
		return runScanPath(scanPath)
	}

	// 分支 2: 显式传了 -c 或当前目录有 .grepom.yml → 加载配置，扫描仓库
	if configFile != "" {
		return runScanWithConfig(args)
	}
	if _, err := os.Stat(".grepom.yml"); err == nil {
		return runScanWithConfig(args)
	}

	// 分支 3: 无配置文件 → 扫描当前目录（仍自动沿父目录查找工作区 gitleaks.toml）
	return runScanCurrentDir()
}

// newScanScanner 创建 scan 使用的 Scanner。
func newScanScanner(gitleaksConfigPath string) *scanner.Scanner {
	return scanner.NewScanner(scanner.Options{
		GitleaksConfigPath: gitleaksConfigPath,
		Strict:             scanStrict,
	})
}

// scanTarget 执行一次扫描：history 为 true 时扫描 git 历史，否则扫描工作区文件。
func scanTarget(s *scanner.Scanner, history bool, path string) (*scanner.Result, error) {
	ctx := context.Background()
	if history {
		return s.ScanGitHistoryResult(ctx, path)
	}
	return s.ScanDirResult(ctx, path)
}

// resolveGitleaksConfig 返回实际使用的 gitleaks 配置路径，空串表示使用 gitleaks 默认规则集。
// 未显式指定时回退到 .grepom.yml 所在目录下的 gitleaks.toml（其次 .gitleaks.toml）。
// 只信任配置目录，不从被扫描的仓库内部加载配置。
func resolveGitleaksConfig(explicit, configDir string) string {
	if explicit != "" {
		return explicit
	}
	for _, name := range []string{"gitleaks.toml", ".gitleaks.toml"} {
		p := filepath.Join(configDir, name)
		if _, err := os.Stat(p); err == nil {
			fmt.Fprintf(os.Stderr, "  Using gitleaks config: %s\n", p)
			return p
		}
	}
	return ""
}

// resolveScanGitleaksConfig 为单目录扫描（当前目录或 -p）解析 gitleaks 配置：
// 1. 显式 --gitleaks-config 优先；
// 2. 显式 -c 时加载该 .grepom.yml 同级 gitleaks.toml（文件不存在则报错，不静默回退）；
// 3. 否则从 targetDir 的严格父目录向上查找 .grepom.yml，加载其同级 gitleaks.toml（其次 .gitleaks.toml）。
// 永不从 targetDir 内部加载，避免被扫描仓库伪造规则绕过扫描。
func resolveScanGitleaksConfig(explicit, targetDir string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if configFile != "" {
		if _, err := os.Stat(configFile); err != nil {
			return "", fmt.Errorf("%w: %s", config.ErrConfigNotFound, configFile)
		}
		absCfg, err := filepath.Abs(configFile)
		if err != nil {
			return "", err
		}
		return resolveGitleaksConfig("", filepath.Dir(absCfg)), nil
	}
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(absTarget)
	for dir != absTarget {
		if _, err := os.Stat(filepath.Join(dir, ".grepom.yml")); err == nil {
			return resolveGitleaksConfig("", dir), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", nil
}

// runScanPath 扫描指定路径（未显式指定 --gitleaks-config 时沿父目录加载工作区 gitleaks.toml）。
func runScanPath(path string) error {
	// 验证路径存在
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("path %q does not exist: %w", path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("path %q is not a directory", path)
	}

	absPath, _ := filepath.Abs(path)
	gitleaksCfg, err := resolveScanGitleaksConfig(scanGitleaksCfg, absPath)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "  Scanning %s...\n", absPath)

	res, err := scanTarget(newScanScanner(gitleaksCfg), scanHistory, path)
	if err != nil {
		return fmt.Errorf("failed to scan %s: %w", path, err)
	}

	for i := range res.Findings {
		res.Findings[i].Repo = absPath
	}
	for i := range res.Ignored {
		res.Ignored[i].Repo = absPath
	}

	return outputFindings(*res)
}

// runScanWithConfig 从当前目录的 .grepom.yml 加载配置并扫描仓库。
func runScanWithConfig(args []string) error {
	absPath, cfg, err := loadConfig()
	if err != nil {
		return err
	}

	gitleaksCfg := resolveGitleaksConfig(scanGitleaksCfg, filepath.Dir(absPath))

	// 解析 repo 列表
	filter, err := buildRepoFilter(cfg, scanGroup, scanVGroup, scanResource, false)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		filter.Name = args[0]
	}

	resolver := repo.NewResolver(cfg)
	repos, err := resolver.ResolveAndFilter(filter)
	if err != nil {
		return err
	}

	if len(repos) == 0 {
		fmt.Println("No repositories found.")
		return nil
	}

	// 过滤已克隆的仓库，收集扫描目标
	type scanTargetInfo struct {
		name string
		path string
	}
	var targets []scanTargetInfo
	var notCloned []string
	for _, r := range repos {
		fullPath := repo.FullPath(cfg.Base, r)
		if git.IsCloned(fullPath) {
			targets = append(targets, scanTargetInfo{name: r.Name, path: fullPath})
		} else {
			notCloned = append(notCloned, r.Name)
		}
	}

	// 提示未克隆的仓库
	for _, name := range notCloned {
		fmt.Fprintf(os.Stderr, "  skipping %s: not cloned\n", name)
	}

	if len(targets) == 0 {
		fmt.Println("No cloned repositories to scan.")
		return nil
	}

	// 打印扫描目标摘要
	targetNames := make([]string, len(targets))
	for i, t := range targets {
		targetNames[i] = t.name
	}
	printScanSummary(targetNames)

	// 创建 scanner
	s := newScanScanner(gitleaksCfg)

	// 并行扫描
	var (
		mu        sync.Mutex
		res       scanner.Result
		completed int
		total     = len(targets)
	)

	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Add(1)
		go func(t scanTargetInfo) {
			defer wg.Done()

			result, err := scanTarget(s, scanHistory, t.path)

			mu.Lock()
			completed++
			fmt.Fprintf(os.Stderr, "  Scanning... %d/%d repos\n", completed, total)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  error: %s: %v\n", t.name, err)
			} else {
				// 设置 repo 名称
				for i := range result.Findings {
					result.Findings[i].Repo = t.name
				}
				for i := range result.Ignored {
					result.Ignored[i].Repo = t.name
				}
				res.Findings = append(res.Findings, result.Findings...)
				res.Ignored = append(res.Ignored, result.Ignored...)
			}
			mu.Unlock()
		}(t)
	}
	wg.Wait()

	return outputFindings(res)
}

// runScanCurrentDir 在当前目录无配置文件时扫描当前工作目录，并沿父目录自动加载工作区 gitleaks.toml。
func runScanCurrentDir() error {
	gitleaksCfg, err := resolveScanGitleaksConfig(scanGitleaksCfg, ".")
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "  Scanning current directory (no config file found)...")

	res, err := scanTarget(newScanScanner(gitleaksCfg), scanHistory, ".")
	if err != nil {
		return fmt.Errorf("failed to scan current directory: %w", err)
	}

	// 设置 repo 名称为当前目录
	dir, _ := os.Getwd()
	for i := range res.Findings {
		res.Findings[i].Repo = dir
	}
	for i := range res.Ignored {
		res.Ignored[i].Repo = dir
	}

	return outputFindings(*res)
}

// printScanSummary 在 stderr 打印扫描目标摘要。
// 仓库数量 ≤5 时逐个列出，>5 时显示前 5 个 + "...and N more"。
func printScanSummary(names []string) {
	const maxShow = 5
	if len(names) <= maxShow {
		fmt.Fprintf(os.Stderr, "  Scanning %s...\n", joinWithComma(names))
	} else {
		shown := joinWithComma(names[:maxShow])
		remaining := len(names) - maxShow
		fmt.Fprintf(os.Stderr, "  Scanning %s, ...and %d more\n", shown, remaining)
	}
}

// outputFindings 根据格式标志将扫描结果输出到指定目标。
func outputFindings(res scanner.Result) error {
	var w io.Writer = os.Stdout
	if scanOutput != "" {
		f, err := os.Create(scanOutput)
		if err != nil {
			return fmt.Errorf("failed to create output file %q: %w", scanOutput, err)
		}
		defer f.Close()
		w = f
	}

	switch scanFormat {
	case "json":
		return outputJSON(w, res)
	default:
		return outputTable(w, res)
	}
}

// outputTable 以表格输出报告项与自动忽略项。
func outputTable(w io.Writer, res scanner.Result) error {
	outputReported(w, res.Findings)
	outputIgnored(w, res.Ignored, scanShowIgnored)
	if len(res.Ignored) > 0 && !scanShowIgnored {
		fmt.Fprintln(w, "  Use --show-ignored to list them, or --strict to disable the filter.")
	}
	return nil
}

// outputReported 按仓库分组输出需要报告的发现项及汇总统计。
func outputReported(w io.Writer, findings []scanner.Finding) {
	if len(findings) == 0 {
		fmt.Fprintln(w, "No secrets found.")
		return
	}

	// 按 repo 分组
	grouped := make(map[string][]scanner.Finding)
	repoSet := make(map[string]bool)
	severityCount := make(map[scanner.Severity]int)

	for _, f := range findings {
		grouped[f.Repo] = append(grouped[f.Repo], f)
		repoSet[f.Repo] = true
		severityCount[f.Severity]++
	}

	// 排序 repo 名称以保证输出稳定
	repoNames := make([]string, 0, len(repoSet))
	for name := range repoSet {
		repoNames = append(repoNames, name)
	}
	sort.Strings(repoNames)

	for _, repoName := range repoNames {
		fmt.Fprintf(w, "\n%s\n", repoName)
		for _, f := range grouped[repoName] {
			truncatedFile := scanner.TruncatePath(f.File, 40)
			masked := scanner.MaskSecret(f.Secret)
			fmt.Fprintf(w, "  %-40s  line %-4d  %-20s  %-8s  %s\n",
				truncatedFile, f.Line, f.RuleID, f.Severity, masked)
		}
	}

	// 汇总统计
	fmt.Fprintf(w, "\nFound %d findings in %d repos.\n", len(findings), len(repoSet))

	var parts []string
	for _, sev := range []scanner.Severity{
		scanner.SeverityCritical,
		scanner.SeverityHigh,
		scanner.SeverityMedium,
		scanner.SeverityLow,
	} {
		if c, ok := severityCount[sev]; ok && c > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c, sev))
		}
	}
	if len(parts) > 0 {
		fmt.Fprintf(w, "  %s\n", joinWithComma(parts))
	}
}

// outputIgnored 输出被自动过滤的明显假值：始终打印计数与原因分布，list 为 true 时逐条列出。
func outputIgnored(w io.Writer, ignored []scanner.Ignored, list bool) {
	if len(ignored) == 0 {
		return
	}
	fmt.Fprintf(w, "Ignored %d obviously-fake value(s): %s.\n", len(ignored), summarizeIgnoreReasons(ignored))
	if !list {
		return
	}

	grouped := make(map[string][]scanner.Ignored)
	repoSet := make(map[string]bool)
	for _, f := range ignored {
		grouped[f.Repo] = append(grouped[f.Repo], f)
		repoSet[f.Repo] = true
	}
	repoNames := make([]string, 0, len(repoSet))
	for name := range repoSet {
		repoNames = append(repoNames, name)
	}
	sort.Strings(repoNames)

	fmt.Fprintln(w, "\nIgnored (obviously-fake values):")
	for _, repoName := range repoNames {
		fmt.Fprintf(w, "\n%s\n", repoName)
		for _, f := range grouped[repoName] {
			truncatedFile := scanner.TruncatePath(f.File, 40)
			masked := scanner.MaskSecret(f.Secret)
			fmt.Fprintf(w, "  [ignored: %-16s] %-40s  line %-4d  %-20s  %s\n",
				f.Reason, truncatedFile, f.Line, f.RuleID, masked)
		}
	}
}

// summarizeIgnoreReasons 按出现次数降序汇总忽略原因。
func summarizeIgnoreReasons(ignored []scanner.Ignored) string {
	counts := make(map[scanner.IgnoreReason]int)
	for _, f := range ignored {
		counts[f.Reason]++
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
	return joinWithComma(parts)
}

func outputJSON(w io.Writer, res scanner.Result) error {
	if !scanShowIgnored || len(res.Ignored) == 0 {
		data, err := scanner.FindingsToJSON(res.Findings)
		if err != nil {
			return fmt.Errorf("JSON serialization failed: %w", err)
		}
		fmt.Fprintln(w, string(data))
		return nil
	}

	// --show-ignored：忽略项一并输出，并带 ignored_reason 字段
	out := make([]any, 0, len(res.Findings)+len(res.Ignored))
	for _, f := range res.Findings {
		out = append(out, f)
	}
	for _, f := range res.Ignored {
		out = append(out, f)
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("JSON serialization failed: %w", err)
	}
	fmt.Fprintln(w, string(data))
	return nil
}

// joinWithComma 将字符串切片用 ", " 连接。
func joinWithComma(parts []string) string {
	result := ""
	for i, p := range parts {
		if i > 0 {
			result += ", "
		}
		result += p
	}
	return result
}
