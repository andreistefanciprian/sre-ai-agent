# SRE AI Agent

A Kubernetes pod monitoring tool that automatically detects pod issues and creates GitHub issues with AI-powered analysis.

## Features

- **Real-time Pod Monitoring**: Watches Kubernetes pods for issues like CrashLoopBackOff, ImagePullBackOff, and pending states
- **AI-Powered Analysis**: Uses OpenAI to generate intelligent summaries and identify probable root causes
- **GitHub Integration**: Automatically creates and manages GitHub issues for pod problems
- **Multi-namespace Support**: Monitor specific namespaces or all namespaces
- **Issue Tracking**: Tracks pod issues over time and updates existing GitHub issues

## Requirements

- Go 1.24.12 or higher
- Access to a Kubernetes cluster
- GitHub Personal Access Token (for issue creation)
- OpenAI API Key (optional, for AI analysis)

## Installation

```bash
go build -o sre-ai-agent .
```

## Configuration

The agent is configured through environment variables:

### Required for GitHub Integration

- `GITHUB_TOKEN`: GitHub personal access token with repo permissions
- `GITHUB_OWNER`: GitHub repository owner/organization
- `GITHUB_REPO`: GitHub repository name

### Optional for AI Analysis

- `OPENAI_API_KEY`: OpenAI API key for AI-powered analysis
- `OPENAI_BASE_URL`: Custom OpenAI API endpoint (default: `https://api.openai.com/v1`)
- `OPENAI_MODEL`: OpenAI model to use (default: `gpt-4o-mini`)

### Kubernetes Configuration

The agent uses your local kubeconfig file (typically `~/.kube/config`) or in-cluster configuration if running inside Kubernetes.

## Usage

```bash
# Monitor default namespace
./sre-ai-agent

# Monitor specific namespace
./sre-ai-agent -namespace production

# Monitor all namespaces
./sre-ai-agent -namespace ""

# List current pods and exit
./sre-ai-agent -list

# Adjust resync and wait periods
./sre-ai-agent -resync 60s -issue-wait 30s

# Set log level
./sre-ai-agent -log-level debug
```

### Command-line Options

- `-namespace`: Kubernetes namespace to monitor (default: `default`, use `""` for all namespaces)
- `-resync`: Resync period for the informer (default: `30s`)
- `-issue-wait`: Time to wait before reporting pod issues (default: `15s`)
- `-log-level`: Logging level: `debug`, `info`, `warn`, `error` (default: `info`)
- `-list`: List current pods and exit (don't watch)

## How It Works

1. **Pod Monitoring**: The agent watches Kubernetes pods using informers
2. **Issue Detection**: Identifies problems like crashes, image pull failures, and pending states
3. **AI Analysis**: If configured, sends pod information to OpenAI for intelligent analysis
4. **GitHub Integration**: Creates GitHub issues with detailed information and AI insights
5. **Issue Management**: Updates existing issues if problems persist, closes them when resolved

## Example Output

When a pod issue is detected, a GitHub issue is created with:

- Pod details (name, namespace, phase, node, duration)
- AI-generated summary and probable root causes
- Detected issues
- Container status and state information
- Pod specification details

## AI Analysis

The AI analysis feature provides:

- **Summary**: A concise description of the problem
- **Probable Root Causes**: 1-3 likely reasons for the issue

This helps SRE teams quickly understand and triage pod problems. The feature gracefully degrades if the OpenAI API key is not provided - issues will still be created without AI analysis.

## Development

### Project Structure

```
.
├── main.go                 # Entry point
├── internal/
│   ├── ai/                 # AI analysis integration
│   │   └── client.go       # OpenAI client
│   ├── gh/                 # GitHub integration
│   │   ├── client.go       # GitHub client
│   │   ├── issues.go       # Issue creation/management
│   │   └── integration.go  # Issue reporter
│   └── k8s/                # Kubernetes integration
│       ├── config.go       # K8s configuration
│       ├── logger.go       # Logging utilities
│       └── monitor.go      # Pod monitoring
└── README.md
```

### Building

```bash
go build -o sre-ai-agent .
```

### Testing

```bash
go test ./...
```

## License

See LICENSE file for details.
