# SRE AI Agent - Kubernetes Health Agent

## Overview
SRE AI Agent is a read-only Kubernetes monitoring agent that detects pod issues, analyzes problems using LLMs, and provides actionable remediation steps via Slack/email notifications.

We're building this SRE agent step by step.

## Architecture

**Core Agent (Go)**
- Monitors pod health across Kubernetes clusters
- Detects CrashLoopBackOff, OOMKilled, ImagePullBackOff, etc.
- Collects pod events and logs for context
- Runs with read-only RBAC permissions

**LLM Analysis (Multi-Provider)**
- Uses LiteLLM proxy for provider flexibility
- Supports Claude, GPT-4, Ollama, and others
- Analyzes events and generates 1-3 remediation steps
- Configured via user preference (ConfigMap)

**Optional Chat UI (Gradio/Python)**
- Interactive troubleshooting interface
- Query cluster health conversationally
- Deployed as separate microservice
- Calls Go agent REST API

**Notifications**
- Slack, email, or PagerDuty alerts
- Deduplication via Redis cache
- Avoids alert fatigue

## Deployment
- Runs as Kubernetes Deployment or CronJob
- Single Go binary (minimal footprint)
- ConfigMap-driven configuration
- Read-only ClusterRole for security

## Key Features
- Provider-agnostic LLM integration
- Real-time or periodic monitoring modes
- Observability via Prometheus metrics
- Optional interactive chat interface
- Zero write permissions to cluster