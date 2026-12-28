# GitHub Integration

This package provides GitHub integration for automatically creating issues when Kubernetes pod problems are detected.

## Features

- **Automatic Issue Creation**: Creates detailed GitHub issues when pod problems are detected
- **Issue Deduplication**: Checks for existing issues before creating new ones
- **Issue Updates**: Updates existing issues if the problem persists
- **Auto-Close**: Closes issues when pod problems are resolved
- **Rich Metadata**: Adds labels, container status, and pod details to issues
- **Severity Levels**: Automatically assigns severity based on issue duration

## Setup

The GitHub integration supports two authentication methods: Personal Access Token (PAT) and GitHub App.

### Option 1: Personal Access Token (PAT)

#### 1. Create a GitHub Personal Access Token

1. Go to GitHub Settings > Developer settings > Personal access tokens > Tokens (classic)
2. Click "Generate new token"
3. Give it a descriptive name (e.g., "K8s Pod Monitor")
4. Select scopes:
   - `repo` (all repository permissions)
   - `read:org` (if using organization repository)
5. Click "Generate token" and copy the token

#### 2. Set Environment Variables

```bash
export GITHUB_TOKEN="ghp_your_token_here"
export GITHUB_OWNER="your-github-username-or-org"
export GITHUB_REPO="your-repository-name"
export CLUSTER_NAME="production"  # Optional: cluster identifier
```

### Option 2: GitHub App (Recommended for Production)

GitHub Apps provide better security with fine-grained permissions and automatic token rotation.

#### 1. Create a GitHub App

1. Go to GitHub Settings > Developer settings > GitHub Apps
2. Click "New GitHub App"
3. Configure the app:
   - **Name**: e.g., "K8s Pod Monitor"
   - **Homepage URL**: Your repository URL
   - **Webhook**: Uncheck "Active" (not needed)
   - **Permissions**:
     - Repository permissions > Issues: Read and write
     - Repository permissions > Metadata: Read-only
4. Click "Create GitHub App"
5. Note the **App ID** shown on the app page
6. Generate a private key and download the `.pem` file

#### 2. Install the App

1. Go to your GitHub App settings
2. Click "Install App" in the sidebar
3. Select the organization/account and repository
4. Note the **Installation ID** from the URL (e.g., `https://github.com/settings/installations/12345678`)

#### 3. Set Environment Variables

```bash
export GITHUB_APP_ID="123456"
export GITHUB_APP_INSTALLATION_ID="12345678"
export GITHUB_APP_PRIVATE_KEY_PATH="/path/to/private-key.pem"
# OR provide the key content directly:
# export GITHUB_APP_PRIVATE_KEY="-----BEGIN RSA PRIVATE KEY-----\n..."
export GITHUB_OWNER="your-github-username-or-org"
export GITHUB_REPO="your-repository-name"
export CLUSTER_NAME="production"  # Optional: cluster identifier
```

### Run the Pod Monitor with GitHub Integration

```bash
# Set environment variables first, then enable with --github flag
go run . --namespace=default --log-level=info --github
```

The `--github` flag enables GitHub integration. All credentials must be configured via environment variables (PAT or GitHub App).

## Usage Examples

### Basic Usage

```go
import "github.com/andreistefanciprian/bob-sre-agent/internal/gh"

// Create GitHub client from environment variables
client, err := gh.NewClientFromEnv()
if err != nil {
    log.Fatal(err)
}

// Create issue reporter
reporter := gh.NewIssueReporter(client, "production")

// Report a pod issue. Pods of the same workload (e.g. all replicas of a
// Deployment) share one GitHub issue.
workload := k8s.Workload{Namespace: "default", Kind: "Deployment", Name: "nginx-app"}
err = reporter.ReportPodIssue(
    workload,
    "nginx-app-586dcb865b-nv4vz",
    []string{"Container 'nginx' in CrashLoopBackOff (restarts: 5)"},
    5*time.Minute,
    pod,
)
```

### Resolving Issues

```go
// When no pod of the workload has problems anymore. The caller must check this:
// closing the issue while another replica still fails would hide that failure.
err = reporter.ResolvePodIssue(workload, 10*time.Minute)
```

### Direct Issue Creation

```go
// Create issue directly
data := &gh.PodIssueData{
    Workload:    k8s.Workload{Namespace: "default", Kind: "Deployment", Name: "nginx-app"},
    PodName:     "nginx-app-586dcb865b-nv4vz",
    Namespace:   "default",
    Issues:      []string{"CrashLoopBackOff"},
    Duration:    5*time.Minute,
    Pod:         pod,
    ClusterName: "production",
}

issue, err := client.CreateIssue(data)
if err != nil {
    log.Fatal(err)
}

fmt.Printf("Created issue #%d: %s\n", issue.GetNumber(), issue.GetHTMLURL())
```

## Issue Format

### Title
```
[production] Workload Issue: default/Deployment/nginx-app
```
The title depends only on the cluster and the workload, never on pod names or durations.
This is what lets a second failing replica find and update the existing issue.

### Labels
- `sre-agent` - Identifies issues created by SRE Bob agent
- `pod-issue` - All pod issues
- `automated` - Automatically created
- `namespace:default` - Namespace where issue occurred
- `cluster:production` - Cluster identifier
- `crashloop`, `image-pull`, `pending`, `terminated` - Issue type
- `severity:high/medium/low` - Based on duration

### Body
The issue body includes:
- Workload (e.g. `Deployment/nginx-app`), first affected pod, namespace, cluster
- Later failing pods of the same workload are added as comments (the description is not edited)
- Issue duration and detection time
- Pod phase and node assignment
- Detailed list of detected issues
- Container status table with ready state, restarts, and current state
- Container error messages
- Pod specification (containers, images, labels)

## Configuration

### Environment Variables for PAT Authentication

| Variable | Description | Example |
|----------|-------------|---------|
| `GITHUB_TOKEN` | GitHub personal access token | `ghp_abc123...` |
| `GITHUB_OWNER` | Repository owner or organization | `myorg` |
| `GITHUB_REPO` | Repository name | `k8s-issues` |

### Environment Variables for GitHub App Authentication

| Variable | Description | Example |
|----------|-------------|---------|
| `GITHUB_APP_ID` | GitHub App ID | `123456` |
| `GITHUB_APP_INSTALLATION_ID` | GitHub App Installation ID | `12345678` |
| `GITHUB_APP_PRIVATE_KEY` | GitHub App private key (PEM content) | `-----BEGIN RSA PRIVATE KEY-----...` |
| `GITHUB_APP_PRIVATE_KEY_PATH` | Path to GitHub App private key file | `/path/to/key.pem` |
| `GITHUB_OWNER` | Repository owner or organization | `myorg` |
| `GITHUB_REPO` | Repository name | `k8s-issues` |

**Note:** If both PAT and GitHub App credentials are configured, GitHub App takes precedence.

### Optional Environment Variables

| Variable | Description | Default |
|----------|-------------|---------|
| `CLUSTER_NAME` | Cluster identifier for multi-cluster setups | Empty |

## Best Practices

1. **Use a Dedicated Repository**: Create a separate repository for pod issues to keep them organized
2. **Set Up Labels**: Pre-create labels in your repository: `sre-agent`, `pod-issue`, `automated`, `crashloop`, `image-pull`, `pending`, `severity:high`, etc.
3. **Configure GitHub Projects**: Link issues to a GitHub Project board for tracking
4. **Set Up Notifications**: Configure GitHub notifications for the issue repository
5. **Regular Cleanup**: Close and archive resolved issues periodically

## Troubleshooting

### "401 Unauthorized" Error
- Check that your `GITHUB_TOKEN` is valid and not expired
- Verify the token has `repo` scope

### "404 Not Found" Error
- Verify `GITHUB_OWNER` and `GITHUB_REPO` are correct
- Ensure the token has access to the repository

### Issues Not Being Created
- Check that GitHub integration is enabled (`--github` flag)
- Verify all environment variables are set
- Check logs for error messages

### Duplicate Issues
- The system checks for existing open issues before creating new ones
- If duplicates occur, check the search functionality in [issues.go](issues.go:108)

## API Reference

### Client

```go
// PAT authentication
func NewClient(token, owner, repo string) (*Client, error)

// GitHub App authentication
func NewClientFromApp(appID, installationID int64, privateKey []byte, owner, repo string) (*Client, error)
func NewClientFromAppKeyFile(appID, installationID int64, privateKeyPath, owner, repo string) (*Client, error)

// Auto-detect from environment (supports both PAT and App)
func NewClientFromEnv() (*Client, error)

// Get authentication type ("pat" or "app")
func (c *Client) GetAuthType() string
```

### IssueReporter

```go
func NewIssueReporter(client *Client, clusterName string) *IssueReporter
func (r *IssueReporter) ReportPodIssue(workload k8s.Workload, podName string, issues []string, duration time.Duration, pod *corev1.Pod) error
func (r *IssueReporter) ResolvePodIssue(workload k8s.Workload, duration time.Duration) error
func (r *IssueReporter) IsEnabled() bool
```

### Issue Operations

```go
func (c *Client) CreateIssue(data *PodIssueData) (*github.Issue, error)
func (c *Client) FindExistingIssue(workload k8s.Workload, clusterName string) (*github.Issue, error)
func (c *Client) AddUpdateComment(issueNumber int, data *PodIssueData) error
func (c *Client) CloseIssue(issueNumber int, resolution string) error
```
