package scanner

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/fatih/semgroup"
	"github.com/zricethezav/gitleaks/v8/config"
	"github.com/zricethezav/gitleaks/v8/sources"
)

// repoFilesSource 实现 gitleaks 的 sources.Source，将工作区文件路径统一归一化为
// 相对扫描根的 `/` 分隔路径。
//
// gitleaks 自带的 sources.Files 会把原始扫描根前缀带进 WalkDir 路径与 Fragment.FilePath，
// 导致绝对路径扫描时：
//   - .gitignore 转出的路径正则匹配到仓库根或上级目录名而整仓误排除；
//   - .gitleaksignore 中不带 commit 的工作区指纹（file:rule:line）因路径前缀不匹配而失效；
//   - Classify 路径否决与结果输出与相对路径扫描（-p .）不一致。
//
// 本实现仅接管目录遍历与路径归一化，文件内容读取、二进制跳过、分块安全切分与归档处理
// 全部复用 gitleaks 的 sources.File。
type repoFilesSource struct {
	root        string
	cfg         *config.Config
	sema        *semgroup.Group
	maxFileSize int // 字节；0 表示不限制
}

// Fragments 遍历 root 下的文件，产出 FilePath 相对 root 归一化的 Fragment。
func (s *repoFilesSource) Fragments(ctx context.Context, yield sources.FragmentsFunc) error {
	info, err := os.Stat(s.root)
	if err != nil {
		return err
	}

	// 单文件目标：以文件名作为归一化路径。
	// 注意：只有库层调用方给 ScanDir / ScanDirResult 传入文件路径才会走到这里；
	// CLI 的 grepom scan -p 只接受目录（见 cmd/scan.go 的 runScanPath）。
	if !info.IsDir() {
		if info.Size() == 0 {
			return nil
		}
		if s.maxFileSize > 0 && info.Size() > int64(s.maxFileSize) {
			return nil
		}
		relSlash := filepath.Base(s.root)
		if shouldSkipNormalizedPath(s.cfg, relSlash, false) {
			return nil
		}
		return s.scanFile(ctx, s.root, relSlash, yield)
	}

	var wg sync.WaitGroup
	walkErr := filepath.WalkDir(s.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsPermission(err) {
				return filepath.SkipDir
			}
			return nil
		}

		rel, err := filepath.Rel(s.root, path)
		if err != nil {
			return nil
		}
		// 根目录本身不参与 allowlist 匹配，避免上级目录或仓库自身名称触发跳过。
		if rel == "." {
			return nil
		}
		relSlash := filepath.ToSlash(rel)

		// 默认不跟随符号链接，与 sources.Files{FollowSymlinks: false} 对齐。
		if d.Type() == fs.ModeSymlink {
			return nil
		}

		fi, err := d.Info()
		if err != nil {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if fi.IsDir() {
			if shouldSkipNormalizedPath(s.cfg, relSlash, true) {
				return filepath.SkipDir
			}
			return nil
		}

		if fi.Size() == 0 {
			return nil
		}
		if s.maxFileSize > 0 && fi.Size() > int64(s.maxFileSize) {
			return nil
		}
		if shouldSkipNormalizedPath(s.cfg, relSlash, false) {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			wg.Add(1)
			filePath := path
			normPath := relSlash
			s.sema.Go(func() error {
				defer wg.Done()
				return s.scanFile(ctx, filePath, normPath, yield)
			})
			return nil
		}
	})

	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		wg.Wait()
		return walkErr
	}
}

func (s *repoFilesSource) scanFile(ctx context.Context, diskPath, relSlash string, yield sources.FragmentsFunc) error {
	f, err := os.Open(diskPath)
	if err != nil {
		if os.IsPermission(err) {
			return nil
		}
		return nil
	}
	defer func() { _ = f.Close() }()

	file := sources.File{
		Content: f,
		Path:    relSlash,
		Config:  s.cfg,
	}
	return file.Fragments(ctx, yield)
}

// shouldSkipNormalizedPath 判断归一化后的相对路径是否应被全局 allowlist 跳过。
// 对目录额外测试末尾带 "/" 的形式，以便 gitignore 目录规则（如 dir/.*）在遍历阶段直接剪枝。
// 带有其他 AND 约束（regex/stopword/commit）的放行规则不在遍历阶段跳过，交由 detector 完整求值。
func shouldSkipNormalizedPath(cfg *config.Config, relSlash string, isDir bool) bool {
	if cfg == nil {
		return false
	}
	for _, a := range cfg.Allowlists {
		if a == nil {
			continue
		}
		if a.MatchCondition == config.AllowlistMatchAnd &&
			(len(a.Regexes) > 0 || len(a.StopWords) > 0 || len(a.Commits) > 0) {
			continue
		}
		if a.PathAllowed(relSlash) || (isDir && a.PathAllowed(relSlash+"/")) {
			return true
		}
	}
	return false
}
