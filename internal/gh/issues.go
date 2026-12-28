package gh

import (
	"fmt"
	"strings"
	"time"

	"github.com/andreistefanciprian/sre-ai-agent/internal/k8s"
	"github.com/google/go-github/v57/github"
	corev1 "k8s.io/api/core/v1"
)

// PodIssueData contains information about a pod issue to be reported
type PodIssueData struct {
	Workload      k8s.Workload // Owner of the pod (e.g. Deployment/web); one GitHub issue per workload
	PodName       string
	Namespace     string
	Issues        []string
	Duration      time.Duration
	Pod           *corev1.Pod
	ClusterName   string   // Optional: cluster identifier
	LLMSummary    string   // Optional: AI-generated summary
	LLMRootCauses []string // Optional: AI-generated root causes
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

// issueTitle returns the title of the issue for a workload. It depends only on the
// cluster and the workload, so every pod of the workload maps to the same title.
func issueTitle(clusterName string, workload k8s.Workload) string {
	clusterPrefix := ""
	if clusterName != "" {
		clusterPrefix = fmt.Sprintf("[%s] ", clusterName)
	}
	return fmt.Sprintf("%sWorkload Issue: %s", clusterPrefix, workload.Key())
}

// generateIssueTitle creates the title for the GitHub issue
func (c *Client) generateIssueTitle(data *PodIssueData) string {
	return issueTitle(data.ClusterName, data.Workload)
}

// podMarker returns a hidden HTML comment that identifies a pod inside an issue description or
// comment. It lets the agent tell, for example after a restart, that a pod was already reported.
func podMarker(data *PodIssueData) string {
	return fmt.Sprintf("<!-- sre-agent:pod=%s/%s -->", data.Namespace, data.PodName)
}

// generateIssueBody creates a detailed markdown body for the GitHub issue
func (c *Client) generateIssueBody(data *PodIssueData) string {
	var body strings.Builder

	// Header
	body.WriteString("## Workload Issue Report\n\n")
	body.WriteString(podMarker(data) + "\n")
	body.WriteString(fmt.Sprintf("- **Workload:** `%s`\n", data.Workload))
	body.WriteString("\n*Other pods of this workload that fail are added as comments below.*\n\n")

	// Pod details
	body.WriteString("### First Affected Pod\n\n")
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
	if data.LLMSummary != "" || len(data.LLMRootCauses) > 0 {
		body.WriteString("### AI Analysis\n\n")

		if data.LLMSummary != "" {
			body.WriteString("**Summary:**\n")
			body.WriteString(fmt.Sprintf("> %s\n\n", data.LLMSummary))
		}

		if len(data.LLMRootCauses) > 0 {
			body.WriteString("**Probable Root Causes:**\n")
			for i, cause := range data.LLMRootCauses {
				body.WriteString(fmt.Sprintf("%d. %s\n", i+1, cause))
			}
			body.WriteString("\n")
		}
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

	// Pod description (JSON)
	body.WriteString("### Pod Description\n\n")
	body.WriteString("<details>\n<summary>Click to expand</summary>\n\n")
	podJSON, err := k8s.DescribePod(data.Pod)
	if err == nil {
		body.WriteString("```json\n")
		body.WriteString(podJSON)
		body.WriteString("\n```\n\n")
	}
	body.WriteString("</details>\n\n")

	// Footer
	body.WriteString("---\n")
	body.WriteString("*This issue was automatically created by the Kubernetes Pod Monitor*\n")

	return body.String()
}

// generateIssueLabels creates appropriate labels for the issue
func (c *Client) generateIssueLabels(data *PodIssueData) []string {
	labels := []string{"sre-agent"}

	// Add namespace label
	labels = append(labels, fmt.Sprintf("namespace:%s", data.Namespace))

	// Add cluster label if available
	if data.ClusterName != "" {
		labels = append(labels, fmt.Sprintf("cluster:%s", data.ClusterName))
	}

	// Add other labels here as needed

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

// FindExistingIssue searches for an open issue of the same workload in the same cluster.
// Returns the issue if found, or nil if not found.
func (c *Client) FindExistingIssue(workload k8s.Workload, clusterName string) (*github.Issue, error) {
	title := issueTitle(clusterName, workload)

	// GitHub search matches words, not exact strings: "default/Deployment/app" also matches
	// "default/Deployment/app-2". Search broadly, then compare the title exactly.
	query := fmt.Sprintf("repo:%s/%s is:issue is:open \"%s\" in:title",
		c.owner, c.repo, workload.Key())
	opts := &github.SearchOptions{
		ListOptions: github.ListOptions{
			PerPage: 30,
		},
	}

	result, _, err := c.client.Search.Issues(c.ctx, query, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to search for existing issues: %v", err)
	}

	for _, issue := range result.Issues {
		if issue.GetTitle() == title {
			return issue, nil
		}
	}
	return nil, nil
}

// AddUpdateComment posts a comment on an existing issue for another pod of the same workload.
// The issue description is left untouched, so subscribers are notified and the history is kept.
func (c *Client) AddUpdateComment(issueNumber int, data *PodIssueData) error {
	var comment strings.Builder
	comment.WriteString(podMarker(data) + "\n")
	comment.WriteString(fmt.Sprintf("## Another pod is affected: `%s`\n\n", data.PodName))
	comment.WriteString(fmt.Sprintf("- **Workload:** `%s`\n", data.Workload))
	comment.WriteString(fmt.Sprintf("- **Namespace:** `%s`\n", data.Namespace))
	if data.Pod != nil {
		comment.WriteString(fmt.Sprintf("- **Pod Phase:** `%s`\n", data.Pod.Status.Phase))
		if data.Pod.Spec.NodeName != "" {
			comment.WriteString(fmt.Sprintf("- **Node:** `%s`\n", data.Pod.Spec.NodeName))
		}
	}
	comment.WriteString(fmt.Sprintf("- **Issue Duration:** %v\n", data.Duration.Round(time.Second)))
	comment.WriteString(fmt.Sprintf("- **Detected At:** %s\n\n", time.Now().Format("2006-01-02 15:04:05 MST")))

	comment.WriteString("**Detected Issues:**\n")
	for i, issue := range data.Issues {
		comment.WriteString(fmt.Sprintf("%d. %s\n", i+1, issue))
	}

	_, _, err := c.client.Issues.CreateComment(c.ctx, c.owner, c.repo, issueNumber, &github.IssueComment{
		Body: github.String(comment.String()),
	})
	if err != nil {
		return fmt.Errorf("failed to add comment: %v", err)
	}
	return nil
}

// PodAlreadyReported reports whether the issue already mentions the pod, either in its
// description (first affected pod) or in one of its comments. The agent keeps no state between
// restarts, so this check prevents posting the same pod again after a restart.
func (c *Client) PodAlreadyReported(issue *github.Issue, data *PodIssueData) (bool, error) {
	marker := podMarker(data)
	if strings.Contains(issue.GetBody(), marker) {
		return true, nil
	}

	opts := &github.IssueListCommentsOptions{ListOptions: github.ListOptions{PerPage: 100}}
	for {
		comments, resp, err := c.client.Issues.ListComments(c.ctx, c.owner, c.repo, issue.GetNumber(), opts)
		if err != nil {
			return false, fmt.Errorf("failed to list comments of issue #%d: %v", issue.GetNumber(), err)
		}
		for _, comment := range comments {
			if strings.Contains(comment.GetBody(), marker) {
				return true, nil
			}
		}
		if resp.NextPage == 0 {
			return false, nil
		}
		opts.Page = resp.NextPage
	}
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
