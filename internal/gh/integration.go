package gh

import (
	"fmt"
	"sync"
	"time"

	"github.com/andreistefanciprian/sre-ai-agent/internal/k8s"
	corev1 "k8s.io/api/core/v1"
)

// IssueReporter handles reporting pod issues to GitHub.
// There is one GitHub issue per workload (for example a Deployment), not per pod.
type IssueReporter struct {
	client      IssueManager
	clusterName string
	enabled     bool

	// Track created issues to avoid duplicates
	mu         sync.Mutex
	issueCache map[string]int // key: workload key (namespace/Kind/name), value: issue number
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
// If an issue already exists for the pod's workload, it adds a comment instead
func (r *IssueReporter) ReportPodIssue(
	workload k8s.Workload,
	podName string,
	issues []string,
	duration time.Duration,
	pod *corev1.Pod,
) error {
	return r.ReportPodIssueWithAnalysis(workload, podName, issues, duration, pod, "", nil)
}

// ReportPodIssueWithAnalysis reports a pod issue to GitHub with LLM analysis.
// If an issue already exists for the pod's workload, a comment is added to it instead of creating a new one.
func (r *IssueReporter) ReportPodIssueWithAnalysis(
	workload k8s.Workload,
	podName string,
	issues []string,
	duration time.Duration,
	pod *corev1.Pod,
	llmSummary string,
	llmRootCauses []string,
) error {
	if !r.enabled {
		return fmt.Errorf("GitHub integration is not enabled")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	key := workload.Key()
	data := &PodIssueData{
		Workload:      workload,
		PodName:       podName,
		Namespace:     workload.Namespace,
		Issues:        issues,
		Duration:      duration,
		Pod:           pod,
		ClusterName:   r.clusterName,
		LLMSummary:    llmSummary,
		LLMRootCauses: llmRootCauses,
	}

	// Check if we already have an issue for this workload
	if issueNumber, exists := r.issueCache[key]; exists {
		if err := r.client.AddUpdateComment(issueNumber, data); err != nil {
			return fmt.Errorf("failed to comment on issue #%d: %v", issueNumber, err)
		}
		return nil
	}

	// Check if an issue already exists in GitHub (e.g. created before an agent restart)
	existingIssue, err := r.client.FindExistingIssue(workload, r.clusterName)
	if err != nil {
		return fmt.Errorf("failed to search for existing issue: %v", err)
	}
	if existingIssue != nil {
		r.issueCache[key] = existingIssue.GetNumber()
		// After an agent restart the pod may already be in the issue (description or comment)
		reported, err := r.client.PodAlreadyReported(existingIssue, data)
		if err != nil {
			return fmt.Errorf("failed to check issue #%d for pod %s: %v", existingIssue.GetNumber(), podName, err)
		}
		if reported {
			return nil
		}
		if err := r.client.AddUpdateComment(existingIssue.GetNumber(), data); err != nil {
			return fmt.Errorf("failed to comment on existing issue #%d: %v", existingIssue.GetNumber(), err)
		}
		return nil
	}

	// Create new issue
	issue, err := r.client.CreateIssue(data)
	if err != nil {
		return fmt.Errorf("failed to create issue: %v", err)
	}
	r.issueCache[key] = issue.GetNumber()
	return nil
}

// ResolvePodIssue closes the GitHub issue of a workload whose pods have all recovered.
// The caller decides when the workload is healthy; this method does not check.
func (r *IssueReporter) ResolvePodIssue(workload k8s.Workload, duration time.Duration) error {
	if !r.enabled {
		return nil // Silently succeed if not enabled
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	key := workload.Key()
	issueNumber, exists := r.issueCache[key]
	if !exists {
		// Try to find it in GitHub
		existingIssue, err := r.client.FindExistingIssue(workload, r.clusterName)
		if err != nil || existingIssue == nil {
			// No issue to close
			return nil
		}
		issueNumber = existingIssue.GetNumber()
	}

	resolution := fmt.Sprintf("All pods of `%s` in namespace `%s` are healthy again after %v.",
		workload, workload.Namespace, duration.Round(time.Second))
	if err := r.client.CloseIssue(issueNumber, resolution); err != nil {
		return fmt.Errorf("failed to close issue #%d: %v", issueNumber, err)
	}

	delete(r.issueCache, key)
	return nil
}

// IsEnabled returns whether GitHub integration is enabled
func (r *IssueReporter) IsEnabled() bool {
	return r.enabled
}

// GetIssueNumber returns the GitHub issue number for a workload, if one exists in cache
func (r *IssueReporter) GetIssueNumber(workload k8s.Workload) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	issueNumber, exists := r.issueCache[workload.Key()]
	return issueNumber, exists
}
