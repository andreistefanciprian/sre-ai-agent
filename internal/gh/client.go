package gh

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"

	"github.com/andreistefanciprian/sre-ai-agent/internal/k8s"
	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v57/github"
	"golang.org/x/oauth2"
)

// IssueManager defines the operations for managing GitHub issues.
// Client implements this interface.
type IssueManager interface {
	CreateIssue(data *PodIssueData) (*github.Issue, error)
	FindExistingIssue(workload k8s.Workload, clusterName string) (*github.Issue, error)
	AddUpdateComment(issueNumber int, data *PodIssueData) error
	PodAlreadyReported(issue *github.Issue, data *PodIssueData) (bool, error)
	CloseIssue(issueNumber int, resolution string) error
}

// Client wraps the GitHub client with repository information
type Client struct {
	client   *github.Client
	owner    string
	repo     string
	ctx      context.Context
	authType string // "pat" or "app"
}

// NewClient creates a new GitHub client using a Personal Access Token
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

	return &Client{
		client:   client,
		owner:    owner,
		repo:     repo,
		ctx:      ctx,
		authType: "pat",
	}, nil
}

// NewClientFromApp creates a new GitHub client using GitHub App authentication
// appID: GitHub App ID
// installationID: GitHub App Installation ID
// privateKey: GitHub App private key (PEM format)
// owner: GitHub repository owner/organization
// repo: GitHub repository name
func NewClientFromApp(appID, installationID int64, privateKey []byte, owner, repo string) (*Client, error) {
	if appID == 0 {
		return nil, fmt.Errorf("GitHub App ID is required")
	}
	if installationID == 0 {
		return nil, fmt.Errorf("GitHub App Installation ID is required")
	}
	if len(privateKey) == 0 {
		return nil, fmt.Errorf("GitHub App private key is required")
	}
	if owner == "" {
		return nil, fmt.Errorf("GitHub owner is required")
	}
	if repo == "" {
		return nil, fmt.Errorf("GitHub repository is required")
	}

	// Create an authenticated transport using the GitHub App credentials
	itr, err := ghinstallation.New(http.DefaultTransport, appID, installationID, privateKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create GitHub App transport: %v", err)
	}

	ctx := context.Background()
	client := github.NewClient(&http.Client{Transport: itr})

	return &Client{
		client:   client,
		owner:    owner,
		repo:     repo,
		ctx:      ctx,
		authType: "app",
	}, nil
}

// NewClientFromAppKeyFile creates a new GitHub client using GitHub App authentication with a key file path
// appID: GitHub App ID
// installationID: GitHub App Installation ID
// privateKeyPath: Path to the GitHub App private key file (PEM format)
// owner: GitHub repository owner/organization
// repo: GitHub repository name
func NewClientFromAppKeyFile(appID, installationID int64, privateKeyPath, owner, repo string) (*Client, error) {
	privateKey, err := os.ReadFile(privateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read private key file: %v", err)
	}

	return NewClientFromApp(appID, installationID, privateKey, owner, repo)
}

// NewClientFromEnv creates a GitHub client using environment variables
// Supports two authentication methods:
//
// Method 1: Personal Access Token (PAT)
//   - GITHUB_TOKEN: GitHub personal access token
//   - GITHUB_OWNER: Repository owner/organization
//   - GITHUB_REPO: Repository name
//
// Method 2: GitHub App
//   - GITHUB_APP_ID: GitHub App ID
//   - GITHUB_APP_INSTALLATION_ID: GitHub App Installation ID
//   - GITHUB_APP_PRIVATE_KEY: GitHub App private key (PEM content) OR
//   - GITHUB_APP_PRIVATE_KEY_PATH: Path to GitHub App private key file
//   - GITHUB_OWNER: Repository owner/organization
//   - GITHUB_REPO: Repository name
//
// If both are configured, GitHub App takes precedence
func NewClientFromEnv() (*Client, error) {
	owner := os.Getenv("GITHUB_OWNER")
	repo := os.Getenv("GITHUB_REPO")

	// Check for GitHub App authentication first
	appIDStr := os.Getenv("GITHUB_APP_ID")
	installationIDStr := os.Getenv("GITHUB_APP_INSTALLATION_ID")

	if appIDStr != "" && installationIDStr != "" {
		appID, err := strconv.ParseInt(appIDStr, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid GITHUB_APP_ID: %v", err)
		}

		installationID, err := strconv.ParseInt(installationIDStr, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid GITHUB_APP_INSTALLATION_ID: %v", err)
		}

		// Check for private key content first, then file path
		privateKey := os.Getenv("GITHUB_APP_PRIVATE_KEY")
		if privateKey != "" {
			return NewClientFromApp(appID, installationID, []byte(privateKey), owner, repo)
		}

		privateKeyPath := os.Getenv("GITHUB_APP_PRIVATE_KEY_PATH")
		if privateKeyPath != "" {
			return NewClientFromAppKeyFile(appID, installationID, privateKeyPath, owner, repo)
		}

		return nil, fmt.Errorf("GitHub App private key is required (set GITHUB_APP_PRIVATE_KEY or GITHUB_APP_PRIVATE_KEY_PATH)")
	}

	// Fall back to PAT authentication
	token := os.Getenv("GITHUB_TOKEN")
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

// GetAuthType returns the authentication type used ("pat" or "app")
func (c *Client) GetAuthType() string {
	return c.authType
}
