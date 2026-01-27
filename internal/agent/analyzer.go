package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// PodAnalysis contains the LLM's analysis of a pod issue
type PodAnalysis struct {
	Summary    string   `json:"summary"`
	RootCauses []string `json:"root_causes"`
	RawOutput  string   `json:"raw_output"`
}

// Analyzer uses an LLM to analyze pod issues
type Analyzer struct {
	client  *Client
	enabled bool
}

// NewAnalyzer creates a new pod issue analyzer
func NewAnalyzer(client *Client) *Analyzer {
	return &Analyzer{
		client:  client,
		enabled: client != nil,
	}
}

// IsEnabled returns whether the analyzer is enabled
func (a *Analyzer) IsEnabled() bool {
	return a.enabled
}

// AnalyzePodIssue analyzes a pod's issues and returns a summary with root causes
func (a *Analyzer) AnalyzePodIssue(ctx context.Context, pod *corev1.Pod, issues []string, duration time.Duration) (*PodAnalysis, error) {
	if !a.enabled {
		return nil, fmt.Errorf("analyzer is not enabled")
	}

	// Build context about the pod
	podContext := a.buildPodContext(pod, issues, duration)

	systemPrompt := `You are an expert Kubernetes SRE assistant. Your job is to analyze pod issues and provide:
1. A clear, concise summary of the problem (2-3 sentences max)
2. 1-3 most likely root causes based on the symptoms

Be specific and actionable. Focus on what's most likely causing the issue based on the error messages and pod state.
Do not include generic advice - focus on this specific issue.

Format your response exactly as follows:
SUMMARY:
[Your summary here]

ROOT CAUSES:
1. [First root cause]
2. [Second root cause - if applicable]
3. [Third root cause - if applicable]`

	userMessage := fmt.Sprintf("Analyze this Kubernetes pod issue:\n\n%s", podContext)

	// Call LLM with a timeout
	ctxWithTimeout, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	response, err := a.client.ChatCompletion(ctxWithTimeout, systemPrompt, userMessage)
	if err != nil {
		return nil, fmt.Errorf("LLM analysis failed: %w", err)
	}

	// Parse the response
	analysis := a.parseResponse(response)
	return analysis, nil
}

// buildPodContext creates a detailed context string about the pod for the LLM
func (a *Analyzer) buildPodContext(pod *corev1.Pod, issues []string, duration time.Duration) string {
	var sb strings.Builder

	sb.WriteString(fmt.Sprintf("Pod Name: %s\n", pod.Name))
	sb.WriteString(fmt.Sprintf("Namespace: %s\n", pod.Namespace))
	sb.WriteString(fmt.Sprintf("Phase: %s\n", pod.Status.Phase))
	sb.WriteString(fmt.Sprintf("Issue Duration: %v\n", duration.Round(time.Second)))

	if pod.Spec.NodeName != "" {
		sb.WriteString(fmt.Sprintf("Node: %s\n", pod.Spec.NodeName))
	}

	sb.WriteString("\n--- Detected Issues ---\n")
	for i, issue := range issues {
		sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, issue))
	}

	sb.WriteString("\n--- Container Status ---\n")
	for _, cs := range pod.Status.ContainerStatuses {
		sb.WriteString(fmt.Sprintf("\nContainer: %s\n", cs.Name))
		sb.WriteString(fmt.Sprintf("  Ready: %v\n", cs.Ready))
		sb.WriteString(fmt.Sprintf("  Restart Count: %d\n", cs.RestartCount))

		if cs.State.Waiting != nil {
			sb.WriteString(fmt.Sprintf("  State: Waiting\n"))
			sb.WriteString(fmt.Sprintf("  Reason: %s\n", cs.State.Waiting.Reason))
			if cs.State.Waiting.Message != "" {
				sb.WriteString(fmt.Sprintf("  Message: %s\n", cs.State.Waiting.Message))
			}
		} else if cs.State.Terminated != nil {
			sb.WriteString(fmt.Sprintf("  State: Terminated\n"))
			sb.WriteString(fmt.Sprintf("  Reason: %s\n", cs.State.Terminated.Reason))
			sb.WriteString(fmt.Sprintf("  Exit Code: %d\n", cs.State.Terminated.ExitCode))
			if cs.State.Terminated.Message != "" {
				sb.WriteString(fmt.Sprintf("  Message: %s\n", cs.State.Terminated.Message))
			}
		} else if cs.State.Running != nil {
			sb.WriteString(fmt.Sprintf("  State: Running\n"))
		}

		if cs.LastTerminationState.Terminated != nil {
			sb.WriteString(fmt.Sprintf("  Last Termination Reason: %s\n", cs.LastTerminationState.Terminated.Reason))
			sb.WriteString(fmt.Sprintf("  Last Exit Code: %d\n", cs.LastTerminationState.Terminated.ExitCode))
		}
	}

	// Init container status
	if len(pod.Status.InitContainerStatuses) > 0 {
		sb.WriteString("\n--- Init Container Status ---\n")
		for _, cs := range pod.Status.InitContainerStatuses {
			sb.WriteString(fmt.Sprintf("\nInit Container: %s\n", cs.Name))
			sb.WriteString(fmt.Sprintf("  Ready: %v\n", cs.Ready))

			if cs.State.Waiting != nil {
				sb.WriteString(fmt.Sprintf("  State: Waiting\n"))
				sb.WriteString(fmt.Sprintf("  Reason: %s\n", cs.State.Waiting.Reason))
				if cs.State.Waiting.Message != "" {
					sb.WriteString(fmt.Sprintf("  Message: %s\n", cs.State.Waiting.Message))
				}
			}
		}
	}

	sb.WriteString("\n--- Container Specs ---\n")
	for _, c := range pod.Spec.Containers {
		sb.WriteString(fmt.Sprintf("\nContainer: %s\n", c.Name))
		sb.WriteString(fmt.Sprintf("  Image: %s\n", c.Image))

		if len(c.Command) > 0 {
			sb.WriteString(fmt.Sprintf("  Command: %v\n", c.Command))
		}

		if c.Resources.Limits != nil || c.Resources.Requests != nil {
			sb.WriteString("  Resources:\n")
			if c.Resources.Requests != nil {
				if cpu := c.Resources.Requests.Cpu(); cpu != nil {
					sb.WriteString(fmt.Sprintf("    CPU Request: %s\n", cpu.String()))
				}
				if mem := c.Resources.Requests.Memory(); mem != nil {
					sb.WriteString(fmt.Sprintf("    Memory Request: %s\n", mem.String()))
				}
			}
			if c.Resources.Limits != nil {
				if cpu := c.Resources.Limits.Cpu(); cpu != nil {
					sb.WriteString(fmt.Sprintf("    CPU Limit: %s\n", cpu.String()))
				}
				if mem := c.Resources.Limits.Memory(); mem != nil {
					sb.WriteString(fmt.Sprintf("    Memory Limit: %s\n", mem.String()))
				}
			}
		}
	}

	// Pod conditions
	if len(pod.Status.Conditions) > 0 {
		sb.WriteString("\n--- Pod Conditions ---\n")
		for _, cond := range pod.Status.Conditions {
			if cond.Status == corev1.ConditionFalse || cond.Reason != "" {
				sb.WriteString(fmt.Sprintf("  %s: %s", cond.Type, cond.Status))
				if cond.Reason != "" {
					sb.WriteString(fmt.Sprintf(" (Reason: %s)", cond.Reason))
				}
				if cond.Message != "" {
					sb.WriteString(fmt.Sprintf(" - %s", cond.Message))
				}
				sb.WriteString("\n")
			}
		}
	}

	return sb.String()
}

// parseResponse extracts the summary and root causes from the LLM response
func (a *Analyzer) parseResponse(response string) *PodAnalysis {
	analysis := &PodAnalysis{
		RawOutput:  response,
		RootCauses: []string{},
	}

	lines := strings.Split(response, "\n")
	inSummary := false
	inRootCauses := false
	var summaryLines []string

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(strings.ToUpper(trimmed), "SUMMARY:") {
			inSummary = true
			inRootCauses = false
			// Check if summary is on the same line
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "SUMMARY:"))
			if rest == "" {
				rest = strings.TrimSpace(strings.TrimPrefix(strings.ToUpper(trimmed), "SUMMARY:"))
				rest = strings.TrimSpace(line[len("SUMMARY:"):])
			}
			if rest != "" {
				summaryLines = append(summaryLines, rest)
			}
			continue
		}

		if strings.HasPrefix(strings.ToUpper(trimmed), "ROOT CAUSES:") || strings.HasPrefix(strings.ToUpper(trimmed), "ROOT CAUSE:") {
			inSummary = false
			inRootCauses = true
			continue
		}

		if inSummary && trimmed != "" {
			summaryLines = append(summaryLines, trimmed)
		}

		if inRootCauses && trimmed != "" {
			// Extract numbered items
			cause := trimmed
			// Remove leading numbers like "1.", "2.", etc.
			for i := 1; i <= 9; i++ {
				prefix := fmt.Sprintf("%d.", i)
				if strings.HasPrefix(cause, prefix) {
					cause = strings.TrimSpace(strings.TrimPrefix(cause, prefix))
					break
				}
				prefix = fmt.Sprintf("%d)", i)
				if strings.HasPrefix(cause, prefix) {
					cause = strings.TrimSpace(strings.TrimPrefix(cause, prefix))
					break
				}
			}
			// Remove bullet points
			cause = strings.TrimPrefix(cause, "- ")
			cause = strings.TrimPrefix(cause, "* ")

			if cause != "" {
				analysis.RootCauses = append(analysis.RootCauses, cause)
			}
		}
	}

	analysis.Summary = strings.Join(summaryLines, " ")

	// If parsing failed, use the raw response as summary
	if analysis.Summary == "" {
		// Take first few sentences as summary
		sentences := strings.Split(response, ".")
		if len(sentences) > 2 {
			analysis.Summary = strings.Join(sentences[:2], ".") + "."
		} else {
			analysis.Summary = response
		}
	}

	return analysis
}
