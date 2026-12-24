package repo

import (
	"strings"
	"testing"

	"github.com/wii/grepom/config"
)

func TestResolveMetadata_AllowsUnsetTokenEnvVars(t *testing.T) {
	t.Setenv("GREPOM_TUI_UNSET_TOKEN", "")
	cfg := &config.Config{
		Base: "/tmp/projects",
		Resources: map[string]config.Resource{
			"missing-env": {
				Provider: "gitlab",
				URL:      "gitlab.example.com",
				Token:    "${GREPOM_TUI_DEFINITELY_UNSET_TOKEN_XYZ}",
			},
			"ready-env": {
				Provider: "github",
				URL:      "github.com",
				Token:    "plain-placeholder-token",
			},
		},
		Groups: []config.Group{
			{
				Name:     "g1",
				Resource: "missing-env",
				Path:     "org/g1",
				Repos: []config.GroupRepo{
					{Name: "app1", URL: "https://gitlab.example.com/org/g1/app1.git", Path: "org/g1/app1"},
				},
			},
			{
				Name:     "g2",
				Resource: "ready-env",
				Path:     "org/g2",
				Repos: []config.GroupRepo{
					{Name: "app2", URL: "https://github.com/org/g2/app2.git", Path: "org/g2/app2"},
				},
			},
		},
	}

	resolver := NewResolver(cfg)
	// ResolveAndFilter must fail due to unset env var on g1
	if _, err := resolver.ResolveAndFilter(Filter{}); err == nil {
		t.Fatal("expected ResolveAndFilter to fail when token env var is unset")
	}

	// ResolveMetadata must succeed without resolving token placeholders
	repos, err := resolver.ResolveMetadata(Filter{})
	if err != nil {
		t.Fatalf("ResolveMetadata failed unexpectedly: %v", err)
	}
	if len(repos) != 2 {
		t.Fatalf("expected 2 repos, got %d", len(repos))
	}

	// On-demand token resolution: fails for app1, succeeds for app2
	if err := ResolveRepoToken(&repos[0]); err == nil || !strings.Contains(err.Error(), "GREPOM_TUI_DEFINITELY_UNSET_TOKEN_XYZ") {
		t.Fatalf("expected missing env var error for app1, got: %v", err)
	}
	if err := ResolveRepoToken(&repos[1]); err != nil {
		t.Fatalf("expected app2 token resolution to succeed, got: %v", err)
	}
	if repos[1].Token != "plain-placeholder-token" {
		t.Fatalf("unexpected resolved token: %q", repos[1].Token)
	}
}
