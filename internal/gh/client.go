package gh

import (
	"context"
	"fmt"
	"os"

	"github.com/andreistefanciprian/bob-sre-agent/internal/ai"
	"github.com/google/go-github/v57/github"
	"golang.org/x/oauth2"
)

// Client wraps the GitHub client with repository information
type Client struct {
	client   *github.Client
	owner    string
	repo     string
	ctx      context.Context
	aiClient *ai.Client
}

// NewClient creates a new GitHub client
// token: GitHub personal access token (required)
// owner: GitHub repository owner/organization
// repo: GitHub repository name
func NewClient(token, owner, repo string) (*Client, error) {
	if token == "" {
		return nil, fmt.Errorf("GitHub token is required (set GITHUB_TOKEN environment variable)")
	}
	if owner == "" {
		return nil, fmt.Errorf("GitHub owner is required")
	}
	if repo == "" {
		return nil, fmt.Errorf("GitHub repository is required")
	}

	ctx := context.Background()
	ts := oauth2.StaticTokenSource(
		&oauth2.Token{AccessToken: token},
	)
	tc := oauth2.NewClient(ctx, ts)

	client := github.NewClient(tc)

	// Initialize AI client (optional, won't fail if not configured)
	aiClient := ai.NewClientFromEnv()

	return &Client{
		client:   client,
		owner:    owner,
		repo:     repo,
		ctx:      ctx,
		aiClient: aiClient,
	}, nil
}

// NewClientFromEnv creates a GitHub client using environment variables
// Required env vars:
// - GITHUB_TOKEN: GitHub personal access token
// - GITHUB_OWNER: Repository owner/organization
// - GITHUB_REPO: Repository name
func NewClientFromEnv() (*Client, error) {
	token := os.Getenv("GITHUB_TOKEN")
	owner := os.Getenv("GITHUB_OWNER")
	repo := os.Getenv("GITHUB_REPO")

	return NewClient(token, owner, repo)
}

// GetOwner returns the repository owner
func (c *Client) GetOwner() string {
	return c.owner
}

// GetRepo returns the repository name
func (c *Client) GetRepo() string {
	return c.repo
}
