package gh

import (
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// IssueReporter handles reporting pod issues to GitHub
type IssueReporter struct {
	client      IssueManager
	clusterName string
	enabled     bool
	// Track created issues to avoid duplicates
	issueCache map[string]int // key: namespace/podName, value: issue number
}

// NewIssueReporter creates a new GitHub issue reporter
func NewIssueReporter(client IssueManager, clusterName string) *IssueReporter {
	return &IssueReporter{
		client:      client,
		clusterName: clusterName,
		enabled:     client != nil,
		issueCache:  make(map[string]int),
	}
}

// ReportPodIssue reports a pod issue to GitHub
// If an issue already exists for this pod, it updates it instead
func (r *IssueReporter) ReportPodIssue(
	podName string,
	namespace string,
	issues []string,
	duration time.Duration,
	pod *corev1.Pod,
) error {
	return r.ReportPodIssueWithAnalysis(podName, namespace, issues, duration, pod, "", nil)
}

// ReportPodIssueWithAnalysis reports a pod issue to GitHub with LLM analysis
func (r *IssueReporter) ReportPodIssueWithAnalysis(
	podName string,
	namespace string,
	issues []string,
	duration time.Duration,
	pod *corev1.Pod,
	llmSummary string,
	llmRootCauses []string,
) error {
	if !r.enabled {
		return fmt.Errorf("GitHub integration is not enabled")
	}

	podKey := fmt.Sprintf("%s/%s", namespace, podName)

	data := &PodIssueData{
		PodName:       podName,
		Namespace:     namespace,
		Issues:        issues,
		Duration:      duration,
		Pod:           pod,
		ClusterName:   r.clusterName,
		LLMSummary:    llmSummary,
		LLMRootCauses: llmRootCauses,
	}

	// Check if we already have an issue for this pod
	if issueNumber, exists := r.issueCache[podKey]; exists {
		// Update existing issue
		_, err := r.client.UpdateIssue(issueNumber, data)
		if err != nil {
			return fmt.Errorf("failed to update issue #%d: %v", issueNumber, err)
		}
		return nil
	}

	// Check if an issue already exists in GitHub
	existingIssue, err := r.client.FindExistingIssue(namespace, podName)
	if err != nil {
		return fmt.Errorf("failed to search for existing issue: %v", err)
	}

	if existingIssue != nil {
		// Update existing issue
		r.issueCache[podKey] = existingIssue.GetNumber()
		_, err := r.client.UpdateIssue(existingIssue.GetNumber(), data)
		if err != nil {
			return fmt.Errorf("failed to update existing issue #%d: %v", existingIssue.GetNumber(), err)
		}
		return nil
	}

	// Create new issue
	issue, err := r.client.CreateIssue(data)
	if err != nil {
		return fmt.Errorf("failed to create issue: %v", err)
	}

	// Cache the issue number
	r.issueCache[podKey] = issue.GetNumber()

	return nil
}

// ResolvePodIssue closes the GitHub issue for a resolved pod problem
func (r *IssueReporter) ResolvePodIssue(namespace, podName string, duration time.Duration) error {
	if !r.enabled {
		return nil // Silently succeed if not enabled
	}

	podKey := fmt.Sprintf("%s/%s", namespace, podName)

	// Check if we have a cached issue number
	issueNumber, exists := r.issueCache[podKey]
	if !exists {
		// Try to find it in GitHub
		existingIssue, err := r.client.FindExistingIssue(namespace, podName)
		if err != nil || existingIssue == nil {
			// No issue to close
			return nil
		}
		issueNumber = existingIssue.GetNumber()
	}

	// Close the issue
	resolution := fmt.Sprintf("Pod `%s/%s` issue resolved after %v.",
		namespace, podName, duration.Round(time.Second))

	err := r.client.CloseIssue(issueNumber, resolution)
	if err != nil {
		return fmt.Errorf("failed to close issue #%d: %v", issueNumber, err)
	}

	// Remove from cache
	delete(r.issueCache, podKey)

	return nil
}

// IsEnabled returns whether GitHub integration is enabled
func (r *IssueReporter) IsEnabled() bool {
	return r.enabled
}

// GetIssueNumber returns the GitHub issue number for a pod, if one exists in cache
func (r *IssueReporter) GetIssueNumber(namespace, podName string) (int, bool) {
	podKey := fmt.Sprintf("%s/%s", namespace, podName)
	issueNumber, exists := r.issueCache[podKey]
	return issueNumber, exists
}
