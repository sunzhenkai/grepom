package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPushWithOutputAndPushBranchWithOutput(t *testing.T) {
	base := t.TempDir()
	bareDir := filepath.Join(base, "origin.git")
	workDir := filepath.Join(base, "work")

	if err := os.MkdirAll(bareDir, 0755); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, bareDir, "init", "--bare", "-b", "main")

	if err := os.MkdirAll(workDir, 0755); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, workDir, "init", "-b", "main")
	runGitForTest(t, workDir, "remote", "add", "origin", bareDir)
	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, workDir, "add", "README.md")
	runGitForTest(t, workDir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "initial")

	out, err := PushBranchWithOutput(workDir, "main")
	if err != nil {
		t.Fatalf("PushBranchWithOutput failed: %v (out=%q)", err, out)
	}

	// Second commit and PushWithOutput
	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("v2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, workDir, "add", "README.md")
	runGitForTest(t, workDir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "second")

	out, err = PushWithOutput(workDir)
	if err != nil {
		t.Fatalf("PushWithOutput failed: %v (out=%q)", err, out)
	}
	if out == "" {
		t.Fatalf("expected non-empty captured git push output")
	}

	// Error path against missing remote
	_, err = PushWithOutput(workDir, "nonexistent-remote", "main")
	if err == nil || !strings.Contains(err.Error(), "git push:") {
		t.Fatalf("expected git push error for nonexistent remote, got: %v", err)
	}
}
