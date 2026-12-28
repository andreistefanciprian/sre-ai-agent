# SRE AI Agent

A read-only Kubernetes monitoring agent that detects pod issues (CrashLoopBackOff, OOMKilled, ImagePullBackOff, etc.), optionally analyzes them with an LLM, and reports findings via GitHub issues.

GitHub issues created by the agent:

![GitHub Issues](gh_issues.png)

Issue detail with LLM analysis and remediation steps:

![GitHub Issue Details](gh_issue_details.png)

## Prerequisites

- Go 1.21+
- Access to a Kubernetes cluster (via kubeconfig or in-cluster config)
- Read-only RBAC: `get`/`list`/`watch` on `pods` and `namespaces`, and `get` on `replicasets` (used to group replicas under their Deployment)
- (Optional) OpenAI API key for LLM analysis
- (Optional) GitHub token or GitHub App credentials for issue creation

## Build

```bash
go build -o sre-ai-agent .
```

## Usage

```bash
# Watch pods in the default namespace
./sre-ai-agent

# Watch a specific namespace
./sre-ai-agent -namespace monitoring

# Watch all namespaces
./sre-ai-agent -namespace ""

# List current pods and exit
./sre-ai-agent -list

# Enable LLM analysis of pod issues
./sre-ai-agent -llm

# Enable GitHub issue creation
./sre-ai-agent -github

# Combine options
./sre-ai-agent -namespace "" -llm -github -log-level debug
```

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-namespace` | `default` | Namespace to monitor (empty string for all) |
| `-resync` | `30s` | Resync period for the Kubernetes informer |
| `-issue-wait` | `15s` | Wait time before reporting issues (filters transient problems) |
| `-log-level` | `info` | Logging level: `debug`, `info`, `warn`, `error` |
| `-list` | `false` | List current pods and exit |
| `-llm` | `false` | Enable LLM analysis of pod issues |
| `-github` | `false` | Enable GitHub issue creation |

## Environment Variables

### LLM Analysis (`-llm`)

| Variable | Required | Description |
|----------|----------|-------------|
| `OPENAI_API_KEY` | Yes | OpenAI API key |
| `OPENAI_MODEL` | No | Model to use (default: `gpt-4o`) |

### GitHub Integration (`-github`)

Supports either a personal access token or a GitHub App.

**Personal Access Token:**

| Variable | Required | Description |
|----------|----------|-------------|
| `GITHUB_TOKEN` | Yes | GitHub personal access token |
| `GITHUB_OWNER` | Yes | Repository owner/organization |
| `GITHUB_REPO` | Yes | Repository name |

**GitHub App:**

| Variable | Required | Description |
|----------|----------|-------------|
| `GITHUB_APP_ID` | Yes | GitHub App ID |
| `GITHUB_APP_INSTALLATION_ID` | Yes | GitHub App installation ID |
| `GITHUB_APP_PRIVATE_KEY` | Yes* | PEM private key content |
| `GITHUB_APP_PRIVATE_KEY_PATH` | Yes* | Path to PEM private key file |
| `GITHUB_OWNER` | Yes | Repository owner/organization |
| `GITHUB_REPO` | Yes | Repository name |

\* Provide either `GITHUB_APP_PRIVATE_KEY` or `GITHUB_APP_PRIVATE_KEY_PATH`.

### Other

| Variable | Required | Description |
|----------|----------|-------------|
| `CLUSTER_NAME` | No | Cluster name included in GitHub issues |
