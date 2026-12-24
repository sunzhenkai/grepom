package scanner

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/wii/grepom/config"
)

// FindWorkspaceConfigInDir returns the path to gitleaks.toml (or .gitleaks.toml)
// inside configDir, or empty string if neither exists.
// Only trusted workspace config directories should be passed here; never pass
// the scanned repository root itself.
func FindWorkspaceConfigInDir(configDir string) string {
	if configDir == "" {
		return ""
	}
	for _, name := range []string{"gitleaks.toml", ".gitleaks.toml"} {
		p := filepath.Join(configDir, name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// ResolveWorkspaceGitleaksConfig resolves the gitleaks config path for scanning
// targetDir without writing anything to stdout/stderr:
//  1. explicit (--gitleaks-config) wins if non-empty.
//  2. explicitConfigFile (-c) loads gitleaks.toml next to that .grepom.yml
//     (and returns config.ErrConfigNotFound if explicitConfigFile does not exist).
//  3. Otherwise walks strict parent directories of targetDir looking for .grepom.yml
//     and loads gitleaks.toml (or .gitleaks.toml) placed next to it.
//
// It never loads a gitleaks config from inside targetDir itself.
func ResolveWorkspaceGitleaksConfig(explicit, explicitConfigFile, targetDir string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if explicitConfigFile != "" {
		if _, err := os.Stat(explicitConfigFile); err != nil {
			return "", fmt.Errorf("%w: %s", config.ErrConfigNotFound, explicitConfigFile)
		}
		absCfg, err := filepath.Abs(explicitConfigFile)
		if err != nil {
			return "", err
		}
		return FindWorkspaceConfigInDir(filepath.Dir(absCfg)), nil
	}
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(absTarget)
	for dir != absTarget {
		if _, err := os.Stat(filepath.Join(dir, ".grepom.yml")); err == nil {
			return FindWorkspaceConfigInDir(dir), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", nil
}
