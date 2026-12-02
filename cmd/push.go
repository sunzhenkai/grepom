package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/wii/grepom/config"
	gitpkg "github.com/wii/grepom/git"
	"github.com/wii/grepom/scanner"
)

var (
	pushForce       bool
	pushGitleaksCfg string
	pushStrict      bool
)

var pushCmd = &cobra.Command{
	Use:   "push [--] [git-push-args...]",
	Short: "Scan for secrets before pushing",
	Long: `Automatically scan the current directory for sensitive information before executing git push.

If secrets are found, push is rejected by default. Use -f/--force to force push (with warning).
Obviously-fake values (placeholders such as sk-YOUR_TOKEN, dictionary or sequential test keys) are ignored and
reported as a count; use --strict to treat every finding as a reason to reject the push.

This command works in any git repository and does not require a grepom config file.
Like scan, it loads a gitleaks.toml (or .gitleaks.toml) placed next to the .grepom.yml found via -c or in
a parent directory, unless --gitleaks-config is given. A gitleaks.toml inside the pushed repository alone
is never loaded.
Use -- to pass remaining arguments through to git push.`,
	Example: `  grepom push                        # Scan and push (if no secrets found)
  grepom push -f                     # Force push even if secrets found (prints warning)
  grepom push -- origin main         # Pass arguments through to git push
  grepom push --gitleaks-config ./rules.toml  # Use custom scan rules
  grepom push --strict               # Reject on any finding, including obviously-fake values`,
	RunE: runPush,
}

func init() {
	pushCmd.Flags().BoolVarP(&pushForce, "force", "f", false, "force push even when secrets are found (still prints warning)")
	pushCmd.Flags().StringVar(&pushGitleaksCfg, "gitleaks-config", "", "path to custom gitleaks.toml config file (default: gitleaks.toml next to .grepom.yml when found)")
	pushCmd.Flags().BoolVar(&pushStrict, "strict", false, "reject on any finding, including obviously-fake values")
	rootCmd.AddCommand(pushCmd)
}

func runPush(cmd *cobra.Command, args []string) error {
	// 检测当前目录是否位于 git 仓库内（支持普通仓库、worktree 及子目录）
	repoRoot, err := gitpkg.RepoRoot(".")
	if err != nil {
		return fmt.Errorf("current directory is not a git repository")
	}

	// 收集透传给 git push 的参数（跳过 cobra 已解析的标志）
	gitArgs := extractGitPushArgs(cmd, args)

	// 解析扫描配置：显式 --gitleaks-config 优先，否则与 scan 对齐加载工作区 gitleaks.toml
	gitleaksCfg, err := resolvePushGitleaksConfig(pushGitleaksCfg)
	if err != nil {
		return err
	}

	// 创建 scanner 并扫描仓库根目录
	s := scanner.NewScanner(scanner.Options{
		GitleaksConfigPath: gitleaksCfg,
		Strict:             pushStrict,
	})

	ctx := context.Background()
	res, err := s.ScanDirResult(ctx, resolvePushScanDir(repoRoot))
	if err != nil {
		return fmt.Errorf("scan failed: %w", err)
	}

	findings := res.Findings
	// 输出自动忽略的明显假值计数，保持过滤过程可见
	outputIgnored(os.Stderr, res.Ignored, false)

	// 有发现项时处理
	if len(findings) > 0 {
		for i := range findings {
			findings[i].Repo = repoRoot
		}

		// 输出扫描结果
		outputReported(os.Stderr, findings)

		if pushForce {
			fmt.Fprintln(os.Stderr, "\n⚠ Secrets detected but push forced")
		} else {
			fmt.Fprintln(os.Stderr, "\n❌ Push rejected: secrets detected. Use -f to force push.")
			return fmt.Errorf("push aborted: %d secret(s) detected", len(findings))
		}
	}

	// 执行 git push
	return gitpkg.Push(repoRoot, gitArgs...)
}

// resolvePushGitleaksConfig 返回 push 使用的 gitleaks 配置路径，空串表示使用内置默认规则。
// 显式 --gitleaks-config 优先；否则与 scan 对齐：定位 .grepom.yml（-c 指定或自当前目录
// 向上查找），加载其所在目录的 gitleaks.toml。只借用 .grepom.yml 所在目录，不解析它，
// 也不从被推送仓库内部单独加载配置；不在任何工作区时回退到内置默认规则。
func resolvePushGitleaksConfig(explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	cfgPath, err := config.FindConfig(configFile)
	if err != nil {
		if configFile != "" {
			// 显式 -c 指向不存在的文件：与其他子命令一致直接报错，不静默回退
			return "", err
		}
		return "", nil
	}
	absPath, err := filepath.Abs(cfgPath)
	if err != nil {
		return "", err
	}
	return resolveGitleaksConfig("", filepath.Dir(absPath)), nil
}

// resolvePushScanDir 返回从当前工作目录到 repoRoot 的相对路径（根目录时为 "."），
// 避免在 scanner 尚未归一化路径时传入绝对路径触发 .gitignore 名称误匹配。
func resolvePushScanDir(repoRoot string) string {
	wd, err := os.Getwd()
	if err != nil {
		return repoRoot
	}
	if realWD, err := filepath.EvalSymlinks(wd); err == nil {
		wd = realWD
	}
	if realRoot, err := filepath.EvalSymlinks(repoRoot); err == nil {
		repoRoot = realRoot
	}
	rel, err := filepath.Rel(wd, repoRoot)
	if err != nil || rel == "" {
		return repoRoot
	}
	return rel
}

// extractGitPushArgs 从命令参数中提取需要透传给 git push 的参数。
// cobra 的 flags 已经被解析，剩余的 args 直接传递给 git push。
func extractGitPushArgs(cmd *cobra.Command, args []string) []string {
	// cobra 在解析 flags 后，剩余的位置参数就是需要透传的参数
	return args
}
