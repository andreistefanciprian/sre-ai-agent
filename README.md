# SRE AI Agent

A read-only Kubernetes monitoring agent that detects pod issues (CrashLoopBackOff, OOMKilled, ImagePullBackOff, etc.), optionally analyzes them with an LLM, and reports findings via GitHub issues.

GitHub issues created by the agent:

![GitHub Issues](gh_issues.png)

Issue detail with LLM analysis and remediation steps:

![GitHub Issue Details](gh_issue_details.png)

## How it works
```mermaid
flowchart TD
    K8s[("Kubernetes API<br/>(read-only)")] -->|pod add / update / delete,<br/>resync every -resync| Informer[Pod informer]
    Informer --> Detect{"detectPodIssues<br/>failed or stuck pod?"}

    Detect -->|healthy| Recovered{"Was the pod tracked<br/>as problematic?"}
    Recovered -->|no| Ignore([ignore])
    Recovered -->|yes| LastPod{"Any other problem pod<br/>in the same workload?"}
    LastPod -->|yes| Keep([keep the issue open])
    LastPod -->|no| Close[Close the GitHub issue<br/>with a resolution comment]

    Detect -->|problem| Resolve["Resolve workload<br/>Pod → ReplicaSet → Deployment"]
    Resolve --> Track["Track the pod and start a timer<br/>(-issue-wait filters transient problems)"]
    Track -->|"timer fires, problem still present"| LLM{"-llm enabled?"}
    LLM -->|yes| OpenAI["OpenAI analysis<br/>summary + root causes"]
    LLM -->|no| Report
    OpenAI --> Report{"-github enabled?"}
    Report -->|no| Console([print report to console])
    Report -->|yes| Find{"Issue for this<br/>workload exists?"}

    Find -->|no| Create["Create issue<br/>one per workload"]
    Find -->|"yes (cache or GitHub lookup)"| Seen{"Pod already in the<br/>description or a comment?"}
    Seen -->|yes| Skip([post nothing])
    Seen -->|no| Comment[Add a comment<br/>for the new pod]
```

**Detected problems:** containers that fail to start (any waiting reason except `ContainerCreating` and
`PodInitializing`, for example `ImagePullBackOff`, `CreateContainerConfigError`, `CrashLoopBackOff`),
terminated containers with a non-zero exit code, failed pods, and pods Pending for more than a minute
(with the scheduler's reason when the pod cannot be scheduled).

**One issue per workload:** replicas of a Deployment share one GitHub issue. The first failing pod
creates it, later pods are added as comments, and the issue closes when no pod of the workload is
failing. Hidden markers in the description and comments let the agent recognise pods it already
reported after a restart.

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
