package gh

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/go-github/v57/github"
	corev1 "k8s.io/api/core/v1"
)

// PodIssueData contains information about a pod issue to be reported
type PodIssueData struct {
	PodName       string
	Namespace     string
	Issues        []string
	Duration      time.Duration
	Pod           *corev1.Pod
	ClusterName   string // Optional: cluster identifier
}

// CreateIssue creates a GitHub issue for a pod problem
func (c *Client) CreateIssue(data *PodIssueData) (*github.Issue, error) {
	title := c.generateIssueTitle(data)
	body := c.generateIssueBody(data)
	labels := c.generateIssueLabels(data)

	issueRequest := &github.IssueRequest{
		Title:  github.String(title),
		Body:   github.String(body),
		Labels: &labels,
	}

	issue, _, err := c.client.Issues.Create(c.ctx, c.owner, c.repo, issueRequest)
	if err != nil {
		return nil, fmt.Errorf("failed to create issue: %v", err)
	}

	return issue, nil
}

// generateIssueTitle creates a concise title for the GitHub issue
func (c *Client) generateIssueTitle(data *PodIssueData) string {
	clusterPrefix := ""
	if data.ClusterName != "" {
		clusterPrefix = fmt.Sprintf("[%s] ", data.ClusterName)
	}

	if len(data.Issues) == 1 {
		// Single issue - use it in the title
		issue := data.Issues[0]
		// Truncate if too long
		if len(issue) > 80 {
			issue = issue[:77] + "..."
		}
		return fmt.Sprintf("%sPod Issue: %s/%s - %s", clusterPrefix, data.Namespace, data.PodName, issue)
	}

	// Multiple issues
	return fmt.Sprintf("%sPod Issue: %s/%s - %d problems detected", clusterPrefix, data.Namespace, data.PodName, len(data.Issues))
}

// generateIssueBody creates a detailed markdown body for the GitHub issue
func (c *Client) generateIssueBody(data *PodIssueData) string {
	var body strings.Builder

	// Header
	body.WriteString("## Pod Issue Report\n\n")

	// Pod details
	body.WriteString("### Pod Details\n\n")
	body.WriteString(fmt.Sprintf("- **Pod Name:** `%s`\n", data.PodName))
	body.WriteString(fmt.Sprintf("- **Namespace:** `%s`\n", data.Namespace))
	if data.ClusterName != "" {
		body.WriteString(fmt.Sprintf("- **Cluster:** `%s`\n", data.ClusterName))
	}
	body.WriteString(fmt.Sprintf("- **Issue Duration:** %v\n", data.Duration.Round(time.Second)))
	body.WriteString(fmt.Sprintf("- **Pod Phase:** `%s`\n", data.Pod.Status.Phase))
	if data.Pod.Spec.NodeName != "" {
		body.WriteString(fmt.Sprintf("- **Node:** `%s`\n", data.Pod.Spec.NodeName))
	}
	body.WriteString(fmt.Sprintf("- **Detected At:** %s\n\n", time.Now().Format("2006-01-02 15:04:05 MST")))

	// AI Analysis (if available)
	if c.aiClient != nil {
		analysis, err := c.aiClient.AnalyzePodIssue(data.Pod, data.Issues)
		if err == nil && analysis != nil {
			body.WriteString("### AI Analysis\n\n")
			body.WriteString("**Summary:**\n")
			body.WriteString(fmt.Sprintf("> %s\n\n", analysis.Summary))
			if len(analysis.RootCauses) > 0 {
				body.WriteString("**Probable Root Causes:**\n")
				for i, cause := range analysis.RootCauses {
					body.WriteString(fmt.Sprintf("%d. %s\n", i+1, cause))
				}
				body.WriteString("\n")
			}
		}
		// Silently ignore AI errors to avoid breaking issue creation
	}

	// Issues
	body.WriteString("### Detected Issues\n\n")
	for i, issue := range data.Issues {
		body.WriteString(fmt.Sprintf("%d. %s\n", i+1, issue))
	}
	body.WriteString("\n")

	// Container status
	if len(data.Pod.Status.ContainerStatuses) > 0 {
		body.WriteString("### Container Status\n\n")
		body.WriteString("| Container | Ready | Restarts | State |\n")
		body.WriteString("|-----------|-------|----------|-------|\n")

		for _, cs := range data.Pod.Status.ContainerStatuses {
			state := "Running"
			if cs.State.Waiting != nil {
				state = fmt.Sprintf("Waiting: %s", cs.State.Waiting.Reason)
			} else if cs.State.Terminated != nil {
				state = fmt.Sprintf("Terminated: %s (exit %d)", cs.State.Terminated.Reason, cs.State.Terminated.ExitCode)
			}

			ready := "✅"
			if !cs.Ready {
				ready = "❌"
			}

			body.WriteString(fmt.Sprintf("| `%s` | %s | %d | %s |\n",
				cs.Name,
				ready,
				cs.RestartCount,
				state))
		}
		body.WriteString("\n")

		// Additional container details
		for _, cs := range data.Pod.Status.ContainerStatuses {
			if cs.State.Waiting != nil && cs.State.Waiting.Message != "" {
				body.WriteString(fmt.Sprintf("**Container `%s` message:**\n```\n%s\n```\n\n",
					cs.Name, cs.State.Waiting.Message))
			}
		}
	}

	// Pod spec info
	body.WriteString("### Pod Specification\n\n")
	body.WriteString("<details>\n<summary>Click to expand</summary>\n\n")

	body.WriteString("**Containers:**\n")
	for _, container := range data.Pod.Spec.Containers {
		body.WriteString(fmt.Sprintf("- `%s` - Image: `%s`\n", container.Name, container.Image))
	}
	body.WriteString("\n")

	if len(data.Pod.Labels) > 0 {
		body.WriteString("**Labels:**\n```yaml\n")
		for k, v := range data.Pod.Labels {
			body.WriteString(fmt.Sprintf("%s: %s\n", k, v))
		}
		body.WriteString("```\n\n")
	}

	body.WriteString("</details>\n\n")

	// Footer
	body.WriteString("---\n")
	body.WriteString("*This issue was automatically created by the Kubernetes Pod Monitor*\n")

	return body.String()
}

// generateIssueLabels creates appropriate labels for the issue
func (c *Client) generateIssueLabels(data *PodIssueData) []string {
	labels := []string{"pod-issue", "automated"}

	// Add namespace label
	labels = append(labels, fmt.Sprintf("namespace:%s", data.Namespace))

	// Add cluster label if available
	if data.ClusterName != "" {
		labels = append(labels, fmt.Sprintf("cluster:%s", data.ClusterName))
	}

	// Add labels based on issue type
	for _, issue := range data.Issues {
		issueLower := strings.ToLower(issue)
		if strings.Contains(issueLower, "crashloopbackoff") {
			labels = append(labels, "crashloop")
		}
		if strings.Contains(issueLower, "imagepullbackoff") {
			labels = append(labels, "image-pull")
		}
		if strings.Contains(issueLower, "pending") {
			labels = append(labels, "pending")
		}
		if strings.Contains(issueLower, "terminated") {
			labels = append(labels, "terminated")
		}
	}

	// Add severity label based on duration
	if data.Duration > 10*time.Minute {
		labels = append(labels, "severity:high")
	} else if data.Duration > 5*time.Minute {
		labels = append(labels, "severity:medium")
	} else {
		labels = append(labels, "severity:low")
	}

	// Deduplicate labels
	return deduplicateLabels(labels)
}

// deduplicateLabels removes duplicate labels
func deduplicateLabels(labels []string) []string {
	seen := make(map[string]bool)
	result := []string{}
	for _, label := range labels {
		if !seen[label] {
			seen[label] = true
			result = append(result, label)
		}
	}
	return result
}

// FindExistingIssue searches for an existing open issue for the same pod
// Returns the issue if found, or nil if not found
func (c *Client) FindExistingIssue(namespace, podName string) (*github.Issue, error) {
	// Search for open issues with the pod name in the title
	query := fmt.Sprintf("repo:%s/%s is:issue is:open \"%s/%s\" in:title",
		c.owner, c.repo, namespace, podName)

	opts := &github.SearchOptions{
		ListOptions: github.ListOptions{
			PerPage: 10,
		},
	}

	result, _, err := c.client.Search.Issues(c.ctx, query, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to search for existing issues: %v", err)
	}

	if result.GetTotal() > 0 {
		// Return the most recent issue
		return result.Issues[0], nil
	}

	return nil, nil
}

// UpdateIssue updates an existing issue with new information
func (c *Client) UpdateIssue(issueNumber int, data *PodIssueData) (*github.Issue, error) {
	// Get existing issue
	existingIssue, _, err := c.client.Issues.Get(c.ctx, c.owner, c.repo, issueNumber)
	if err != nil {
		return nil, fmt.Errorf("failed to get existing issue: %v", err)
	}

	// Append update to existing body
	updateText := fmt.Sprintf("\n\n---\n\n## Update: %s\n\n",
		time.Now().Format("2006-01-02 15:04:05 MST"))
	updateText += fmt.Sprintf("Pod issue still present after %v.\n\n", data.Duration.Round(time.Second))
	updateText += "**Current Issues:**\n"
	for i, issue := range data.Issues {
		updateText += fmt.Sprintf("%d. %s\n", i+1, issue)
	}

	newBody := existingIssue.GetBody() + updateText

	issueRequest := &github.IssueRequest{
		Body: github.String(newBody),
	}

	issue, _, err := c.client.Issues.Edit(c.ctx, c.owner, c.repo, issueNumber, issueRequest)
	if err != nil {
		return nil, fmt.Errorf("failed to update issue: %v", err)
	}

	return issue, nil
}

// CloseIssue closes an issue when a pod problem is resolved
func (c *Client) CloseIssue(issueNumber int, resolution string) error {
	// Add resolution comment
	comment := fmt.Sprintf("✅ **Issue Resolved**\n\n%s\n\nClosed at: %s",
		resolution,
		time.Now().Format("2006-01-02 15:04:05 MST"))

	_, _, err := c.client.Issues.CreateComment(c.ctx, c.owner, c.repo, issueNumber, &github.IssueComment{
		Body: github.String(comment),
	})
	if err != nil {
		return fmt.Errorf("failed to add resolution comment: %v", err)
	}

	// Close the issue
	state := "closed"
	_, _, err = c.client.Issues.Edit(c.ctx, c.owner, c.repo, issueNumber, &github.IssueRequest{
		State: &state,
	})
	if err != nil {
		return fmt.Errorf("failed to close issue: %v", err)
	}

	return nil
}
