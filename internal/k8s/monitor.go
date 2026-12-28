package k8s

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/andreistefanciprian/sre-ai-agent/internal/agent"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

// PodIssueReporter defines the interface for reporting pod issues to an external tracker (e.g. GitHub).
type PodIssueReporter interface {
	IsEnabled() bool
	// ReportPodIssueWithAnalysis reports a problem pod. Pods of the same workload share one issue.
	ReportPodIssueWithAnalysis(workload Workload, podName string, issues []string, duration time.Duration, pod *corev1.Pod, llmSummary string, llmRootCauses []string) error
	// ResolvePodIssue closes the issue of a workload. Call it only when no pod of the workload has problems.
	ResolvePodIssue(workload Workload, duration time.Duration) error
}

// PodIssue tracks a pod with problems and when we first detected it
type PodIssue struct {
	PodKey    string
	PodName   string
	Namespace string
	Workload  Workload
	FirstSeen time.Time
	Issues    []string
	Timer     *time.Timer
	Pod       *corev1.Pod
	Reported  bool // true if issue has been reported to GitHub
}

// PodMonitor handles pod monitoring using informers
type PodMonitor struct {
	clientset       *kubernetes.Clientset
	namespace       string
	informer        cache.SharedIndexInformer
	problemPods     map[string]*PodIssue // key is namespace/name
	problemPodsMux  sync.Mutex
	issueWaitPeriod time.Duration
	logger          *Logger
	issueReporter   PodIssueReporter
	analyzer        *agent.Analyzer
	resolver        *WorkloadResolver
}

// NewPodMonitor creates a new pod monitor with informer
func NewPodMonitor(clientset *kubernetes.Clientset, namespace string, resyncPeriod, issueWaitPeriod time.Duration, logger *Logger) *PodMonitor {
	var factory informers.SharedInformerFactory

	// If namespace is empty, monitor all namespaces
	if namespace == "" {
		factory = informers.NewSharedInformerFactory(clientset, resyncPeriod)
	} else {
		factory = informers.NewSharedInformerFactoryWithOptions(
			clientset,
			resyncPeriod,
			informers.WithNamespace(namespace),
		)
	}

	podInformer := factory.Core().V1().Pods().Informer()

	return &PodMonitor{
		clientset:       clientset,
		namespace:       namespace,
		informer:        podInformer,
		problemPods:     make(map[string]*PodIssue),
		issueWaitPeriod: issueWaitPeriod,
		logger:          logger,
		resolver:        NewWorkloadResolver(clientset, logger),
	}
}

// SetIssueReporter sets the issue reporter for the monitor
func (pm *PodMonitor) SetIssueReporter(reporter PodIssueReporter) {
	pm.issueReporter = reporter
}

// SetAnalyzer sets the LLM analyzer for the monitor
func (pm *PodMonitor) SetAnalyzer(analyzer *agent.Analyzer) {
	pm.analyzer = analyzer
}

// Start begins monitoring pods with event handlers
func (pm *PodMonitor) Start(ctx context.Context) error {
	// Register event handlers
	_, err := pm.informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: func(obj any) {
			pod := obj.(*corev1.Pod)
			pm.handlePodAdd(pod)
		},
		UpdateFunc: func(oldObj, newObj any) {
			oldPod := oldObj.(*corev1.Pod)
			newPod := newObj.(*corev1.Pod)
			pm.handlePodUpdate(oldPod, newPod)
		},
		DeleteFunc: func(obj any) {
			pod := obj.(*corev1.Pod)
			pm.handlePodDelete(pod)
		},
	})
	if err != nil {
		return fmt.Errorf("failed to add event handler: %v", err)
	}

	// Start the informer
	go pm.informer.Run(ctx.Done())

	// Wait for cache to sync
	log.Println("Waiting for informer cache to sync...")
	if !cache.WaitForCacheSync(ctx.Done(), pm.informer.HasSynced) {
		return fmt.Errorf("failed to sync informer cache")
	}

	if pm.namespace == "" {
		log.Println("Informer cache synced. Monitoring pods in all namespaces")
	} else {
		log.Printf("Informer cache synced. Monitoring pods in namespace '%s'\n", pm.namespace)
	}

	log.Printf("Issue tracking enabled: pods with problems will be reported after %v\n", pm.issueWaitPeriod)
	return nil
}

// handlePodAdd handles new pod creation events
func (pm *PodMonitor) handlePodAdd(pod *corev1.Pod) {
	// Check if pod has issues and track it
	pm.trackPodIssues(pod)

	timestamp := time.Now().Format("15:04:05")
	if pm.namespace == "" {
		fmt.Printf("[%s] 🟢 POD ADDED: %s (namespace: %s)\n", timestamp, pod.Name, pod.Namespace)
	} else {
		fmt.Printf("[%s] 🟢 POD ADDED: %s\n", timestamp, pod.Name)
	}
	fmt.Printf("  Status: %s\n", pod.Status.Phase)
	fmt.Printf("  Node: %s\n", pod.Spec.NodeName)
	fmt.Printf("  Labels: %v\n", pod.Labels)
	fmt.Println()
}

// handlePodUpdate handles pod modification events
func (pm *PodMonitor) handlePodUpdate(oldPod, newPod *corev1.Pod) {
	// Check if pod has issues and track it
	pm.trackPodIssues(newPod)

	// Only log significant changes to reduce noise
	if pm.hasSignificantChange(oldPod, newPod) {
		timestamp := time.Now().Format("15:04:05")
		if pm.namespace == "" {
			fmt.Printf("[%s] 🔄 POD UPDATED: %s (namespace: %s)\n", timestamp, newPod.Name, newPod.Namespace)
		} else {
			fmt.Printf("[%s] 🔄 POD UPDATED: %s\n", timestamp, newPod.Name)
		}

		// Check what changed
		if oldPod.Status.Phase != newPod.Status.Phase {
			fmt.Printf("  Phase changed: %s -> %s\n", oldPod.Status.Phase, newPod.Status.Phase)
		}

		oldReady := countReadyContainers(oldPod)
		newReady := countReadyContainers(newPod)
		if oldReady != newReady {
			fmt.Printf("  Ready containers: %d/%d -> %d/%d\n",
				oldReady, len(oldPod.Spec.Containers),
				newReady, len(newPod.Spec.Containers))
		}

		oldRestarts := countRestarts(oldPod)
		newRestarts := countRestarts(newPod)
		if oldRestarts != newRestarts {
			fmt.Printf("  ⚠️  Restarts: %d -> %d\n", oldRestarts, newRestarts)
		}

		// Check for container state changes
		pm.checkContainerStates(oldPod, newPod)

		fmt.Println()
	}
}

// handlePodDelete handles pod deletion events
func (pm *PodMonitor) handlePodDelete(pod *corev1.Pod) {
	// Remove from issue tracking if present
	podKey := fmt.Sprintf("%s/%s", pod.Namespace, pod.Name)
	pm.problemPodsMux.Lock()
	if existingIssue, exists := pm.problemPods[podKey]; exists {
		duration := time.Since(existingIssue.FirstSeen)
		pm.logger.Info("Pod deleted with tracked issues: %s", podKey)
		if existingIssue.Timer != nil {
			existingIssue.Timer.Stop()
			pm.logger.Debug("Timer cancelled for deleted pod %s", podKey)
		}
		delete(pm.problemPods, podKey)
		pm.resolveWorkloadIfClear(existingIssue.Workload, duration)
	}
	pm.problemPodsMux.Unlock()

	// Pods that were never tracked as problematic are ignored on purpose. With one issue per
	// workload, deleting a healthy replica must not close the issue of its broken siblings.
	timestamp := time.Now().Format("15:04:05")
	if pm.namespace == "" {
		fmt.Printf("[%s] 🔴 POD DELETED: %s (namespace: %s)\n", timestamp, pod.Name, pod.Namespace)
	} else {
		fmt.Printf("[%s] 🔴 POD DELETED: %s\n", timestamp, pod.Name)
	}
	fmt.Printf("  Final Status: %s\n", pod.Status.Phase)
	fmt.Println()
}

// hasSignificantChange determines if a pod update is worth logging
func (pm *PodMonitor) hasSignificantChange(oldPod, newPod *corev1.Pod) bool {
	// Phase changed
	if oldPod.Status.Phase != newPod.Status.Phase {
		return true
	}

	// Ready state changed
	if countReadyContainers(oldPod) != countReadyContainers(newPod) {
		return true
	}

	// Restart count changed
	if countRestarts(oldPod) != countRestarts(newPod) {
		return true
	}

	// Container states changed
	if len(oldPod.Status.ContainerStatuses) != len(newPod.Status.ContainerStatuses) {
		return true
	}

	for i := range oldPod.Status.ContainerStatuses {
		oldState := oldPod.Status.ContainerStatuses[i].State
		newState := newPod.Status.ContainerStatuses[i].State

		// Check if state transitioned
		if (oldState.Running != nil && newState.Running == nil) ||
			(oldState.Waiting != nil && newState.Waiting == nil) ||
			(oldState.Terminated != nil && newState.Terminated == nil) ||
			(oldState.Running == nil && newState.Running != nil) ||
			(oldState.Waiting == nil && newState.Waiting != nil) ||
			(oldState.Terminated == nil && newState.Terminated != nil) {
			return true
		}
	}

	return false
}

// checkContainerStates logs container state transitions
func (pm *PodMonitor) checkContainerStates(oldPod, newPod *corev1.Pod) {
	for i, newStatus := range newPod.Status.ContainerStatuses {
		if i >= len(oldPod.Status.ContainerStatuses) {
			continue
		}

		oldStatus := oldPod.Status.ContainerStatuses[i]

		// Check for crash/termination
		if newStatus.State.Terminated != nil && oldStatus.State.Terminated == nil {
			fmt.Printf("  ❌ Container '%s' terminated: %s (exit code: %d)\n",
				newStatus.Name,
				newStatus.State.Terminated.Reason,
				newStatus.State.Terminated.ExitCode)
		}

		// Check for waiting state
		if newStatus.State.Waiting != nil && oldStatus.State.Waiting == nil {
			fmt.Printf("  ⏳ Container '%s' waiting: %s\n",
				newStatus.Name,
				newStatus.State.Waiting.Reason)
		}

		// Check for running state
		if newStatus.State.Running != nil && oldStatus.State.Running == nil {
			fmt.Printf("  ✅ Container '%s' is now running\n", newStatus.Name)
		}
	}
}

// detectPodIssues checks if a pod has any issues
func (pm *PodMonitor) detectPodIssues(pod *corev1.Pod) []string {
	var issues []string

	// Check pod phase
	if pod.Status.Phase == corev1.PodFailed {
		issues = append(issues, fmt.Sprintf("Pod in Failed state: %s", pod.Status.Reason))
	}

	// Check if pod is stuck in pending
	if pod.Status.Phase == corev1.PodPending {
		podAge := time.Since(pod.CreationTimestamp.Time)
		if podAge > pendingGracePeriod {
			issues = append(issues, fmt.Sprintf("Pod stuck in Pending state for %v", podAge.Round(time.Second)))
			// Explain why the scheduler could not place the pod (e.g. insufficient cpu)
			if cond := schedulingFailure(pod); cond != nil {
				issues = append(issues, fmt.Sprintf("Pod cannot be scheduled: %s - %s", cond.Reason, cond.Message))
			}
		}
	}

	// Check container statuses
	for _, containerStatus := range pod.Status.ContainerStatuses {
		// Check if container is not ready. A container that fails to start (bad image, missing
		// ConfigMap, ...) never runs, so its pod stays Pending and must be checked regardless of the phase.
		waiting := containerStatus.State.Waiting
		if !containerStatus.Ready && (pod.Status.Phase == corev1.PodRunning || isFailingWaitState(waiting)) {
			if waiting != nil {
				issues = append(issues, fmt.Sprintf("Container '%s' not ready: %s - %s",
					containerStatus.Name,
					containerStatus.State.Waiting.Reason,
					containerStatus.State.Waiting.Message))
			}
		}

		// Check for crash loops (restarts)
		if containerStatus.RestartCount > 0 {
			if containerStatus.State.Waiting != nil &&
				(containerStatus.State.Waiting.Reason == "CrashLoopBackOff" ||
					containerStatus.State.Waiting.Reason == "ImagePullBackOff") {
				issues = append(issues, fmt.Sprintf("Container '%s' in %s (restarts: %d)",
					containerStatus.Name,
					containerStatus.State.Waiting.Reason,
					containerStatus.RestartCount))
			}
		}

		// Check for terminated containers
		if containerStatus.State.Terminated != nil && containerStatus.State.Terminated.ExitCode != 0 {
			issues = append(issues, fmt.Sprintf("Container '%s' terminated with exit code %d: %s",
				containerStatus.Name,
				containerStatus.State.Terminated.ExitCode,
				containerStatus.State.Terminated.Reason))
		}
	}

	// Check init container statuses
	for _, initStatus := range pod.Status.InitContainerStatuses {
		if isFailingWaitState(initStatus.State.Waiting) {
			issues = append(issues, fmt.Sprintf("Init container '%s' not ready: %s - %s",
				initStatus.Name,
				initStatus.State.Waiting.Reason,
				initStatus.State.Waiting.Message))
		}
	}

	return issues
}

// trackPodIssues monitors pods with issues and reports them after wait period
func (pm *PodMonitor) trackPodIssues(pod *corev1.Pod) {
	podKey := fmt.Sprintf("%s/%s", pod.Namespace, pod.Name)
	issues := pm.detectPodIssues(pod)

	// Resolve the workload before taking the lock because it can call the API.
	var workload Workload
	if len(issues) > 0 {
		workload = pm.resolver.Resolve(context.Background(), pod)
	}

	pm.logger.Debug("trackPodIssues: checking pod %s", podKey)

	pm.problemPodsMux.Lock()
	defer pm.problemPodsMux.Unlock()

	// If no issues, remove from tracking and cancel any pending timers
	if len(issues) == 0 {
		if existingIssue, exists := pm.problemPods[podKey]; exists {
			duration := time.Since(existingIssue.FirstSeen)
			pm.logger.Info("Issue resolved: pod=%s, duration=%v", podKey, duration.Round(time.Second))
			if existingIssue.Timer != nil {
				existingIssue.Timer.Stop()
				pm.logger.Debug("Timer cancelled for pod %s", podKey)
			}
			delete(pm.problemPods, podKey)
			pm.resolveWorkloadIfClear(existingIssue.Workload, duration)
		}
		return
	}

	pm.logger.Debug("Detected %d issue(s) for pod %s", len(issues), podKey)

	// If pod already being tracked, update it
	if existingIssue, exists := pm.problemPods[podKey]; exists {
		pm.logger.Debug("Updating existing issue tracking for pod %s", podKey)
		existingIssue.Issues = issues
		existingIssue.Pod = pod
		return
	}

	// New issue detected, start tracking
	pm.logger.Info("New issue detected: pod=%s, issues=%d", podKey, len(issues))
	for i, issue := range issues {
		pm.logger.Debug("  Issue %d: %s", i+1, issue)
	}

	podIssue := &PodIssue{
		PodKey:    podKey,
		PodName:   pod.Name,
		Namespace: pod.Namespace,
		Workload:  workload,
		FirstSeen: time.Now(),
		Issues:    issues,
		Pod:       pod,
	}

	// Create a timer to report the issue after wait period
	pm.logger.Debug("Scheduling report timer for pod %s (wait=%v)", podKey, pm.issueWaitPeriod)
	podIssue.Timer = time.AfterFunc(pm.issueWaitPeriod, func() {
		pm.reportPodIssue(podIssue)
	})

	pm.problemPods[podKey] = podIssue
}

// resolveWorkloadIfClear closes the workload's issue once none of its pods has problems.
// The caller must hold problemPodsMux and must already have removed the recovered pod.
func (pm *PodMonitor) resolveWorkloadIfClear(workload Workload, duration time.Duration) {
	for _, other := range pm.problemPods {
		if other.Workload == workload {
			pm.logger.Debug("Workload %s still has problem pods (e.g. %s), keeping issue open", workload.Key(), other.PodKey)
			return
		}
	}
	if pm.issueReporter == nil || !pm.issueReporter.IsEnabled() {
		return
	}
	pm.logger.Info("All pods of %s recovered, closing GitHub issue", workload.Key())
	if err := pm.issueReporter.ResolvePodIssue(workload, duration); err != nil {
		pm.logger.Error("Failed to close GitHub issue: %v", err)
	}
}

// reportPodIssue generates a report for a pod that has been in a problematic state
func (pm *PodMonitor) reportPodIssue(issue *PodIssue) {
	pm.problemPodsMux.Lock()
	defer pm.problemPodsMux.Unlock()

	pm.logger.Debug("reportPodIssue: generating report for pod %s", issue.PodKey)

	// Check if issue still exists and hasn't been reported yet
	if _, exists := pm.problemPods[issue.PodKey]; !exists {
		pm.logger.Debug("Issue no longer tracked for pod %s, skipping report", issue.PodKey)
		return // Issue was resolved
	}
	if issue.Reported {
		pm.logger.Debug("Issue already reported for pod %s, skipping", issue.PodKey)
		return
	}

	// Re-check current state
	currentIssues := pm.detectPodIssues(issue.Pod)
	if len(currentIssues) == 0 {
		pm.logger.Info("Issue resolved before report: pod=%s", issue.PodKey)
		delete(pm.problemPods, issue.PodKey)
		return // Issue resolved
	}

	// Generate report
	duration := time.Since(issue.FirstSeen).Round(time.Second)
	pm.logger.Warn("Generating issue report for pod %s (duration: %v, issues: %d)", issue.PodKey, duration, len(currentIssues))
	timestamp := time.Now().Format("15:04:05")

	fmt.Println("\n" + strings.Repeat("=", 80))
	fmt.Printf("🚨 ISSUE REPORT [%s]\n", timestamp)
	fmt.Println(strings.Repeat("=", 80))

	if pm.namespace == "" {
		fmt.Printf("Pod: %s (namespace: %s)\n", issue.PodName, issue.Namespace)
	} else {
		fmt.Printf("Pod: %s\n", issue.PodName)
	}

	fmt.Printf("Issue Duration: %v\n", duration)
	fmt.Printf("Pod Phase: %s\n", issue.Pod.Status.Phase)
	fmt.Printf("Node: %s\n", issue.Pod.Spec.NodeName)

	fmt.Println("\nDetected Issues:")
	for i, iss := range currentIssues {
		fmt.Printf("  %d. %s\n", i+1, iss)
	}

	// Show container details
	if len(issue.Pod.Status.ContainerStatuses) > 0 {
		fmt.Println("\nContainer Status:")
		for _, cs := range issue.Pod.Status.ContainerStatuses {
			fmt.Printf("  - %s: Ready=%v, Restarts=%d\n", cs.Name, cs.Ready, cs.RestartCount)
			if cs.State.Waiting != nil {
				fmt.Printf("    Waiting: %s\n", cs.State.Waiting.Reason)
				if cs.State.Waiting.Message != "" {
					fmt.Printf("    Message: %s\n", cs.State.Waiting.Message)
				}
			}
		}
	}

	// Show recent events would require additional API calls
	// Could be added as an enhancement

	fmt.Println(strings.Repeat("=", 80))
	fmt.Println()

	// Analyze with LLM if enabled
	var llmSummary string
	var llmRootCauses []string
	if pm.analyzer != nil && pm.analyzer.IsEnabled() {
		pm.logger.Info("Analyzing pod issue with LLM for %s", issue.PodKey)
		analysis, err := pm.analyzer.AnalyzePodIssue(context.Background(), issue.Pod, currentIssues, duration)
		if err != nil {
			pm.logger.Error("LLM analysis failed: %v", err)
		} else {
			llmSummary = analysis.Summary
			llmRootCauses = analysis.RootCauses
			pm.logger.Info("LLM analysis complete for %s", issue.PodKey)

			// Print analysis to console
			fmt.Println("\nAI Analysis:")
			fmt.Printf("  Summary: %s\n", analysis.Summary)
			if len(analysis.RootCauses) > 0 {
				fmt.Println("  Root Causes:")
				for i, cause := range analysis.RootCauses {
					fmt.Printf("    %d. %s\n", i+1, cause)
				}
			}
			fmt.Println()
		}
	}

	// Report to GitHub if enabled
	if pm.issueReporter != nil && pm.issueReporter.IsEnabled() {
		pm.logger.Info("Creating GitHub issue for pod %s", issue.PodKey)
		err := pm.issueReporter.ReportPodIssueWithAnalysis(
			issue.Workload,
			issue.PodName,
			currentIssues,
			duration,
			issue.Pod,
			llmSummary,
			llmRootCauses,
		)
		if err != nil {
			pm.logger.Error("Failed to create GitHub issue: %v", err)
		} else {
			pm.logger.Info("GitHub issue created/updated for pod %s", issue.PodKey)
		}
	}

	// Mark as reported (keep tracking until pod is healthy or deleted)
	issue.Reported = true
}

// ListCurrentPods lists all pods currently in the cache
func (pm *PodMonitor) ListCurrentPods() {
	pods := pm.informer.GetStore().List()

	if pm.namespace == "" {
		fmt.Printf("\n=== Current Pods in all namespaces (from cache) ===\n")
	} else {
		fmt.Printf("\n=== Current Pods in namespace '%s' (from cache) ===\n", pm.namespace)
	}
	fmt.Printf("Total pods: %d\n\n", len(pods))

	for _, obj := range pods {
		pod := obj.(*corev1.Pod)
		if pm.namespace == "" {
			fmt.Printf("Pod: %s (namespace: %s)\n", pod.Name, pod.Namespace)
		} else {
			fmt.Printf("Pod: %s\n", pod.Name)
		}
		fmt.Printf("  Status: %s\n", pod.Status.Phase)
		fmt.Printf("  Node: %s\n", pod.Spec.NodeName)
		fmt.Printf("  Ready: %d/%d\n", countReadyContainers(pod), len(pod.Spec.Containers))
		fmt.Printf("  Restarts: %d\n", countRestarts(pod))
		fmt.Printf("  Age: %s\n", time.Since(pod.CreationTimestamp.Time).Round(time.Second))
		fmt.Println()
	}
}

// countReadyContainers counts how many containers in a pod are ready
func countReadyContainers(pod *corev1.Pod) int {
	ready := 0
	for _, status := range pod.Status.ContainerStatuses {
		if status.Ready {
			ready++
		}
	}
	return ready
}

// countRestarts counts total container restarts in a pod
func countRestarts(pod *corev1.Pod) int32 {
	var restarts int32
	for _, status := range pod.Status.ContainerStatuses {
		restarts += status.RestartCount
	}
	return restarts
}

// pendingGracePeriod is how long a pod may stay Pending before it is reported.
const pendingGracePeriod = time.Minute

// normalWaitingReasons are the only waiting reasons the kubelet sets on a healthy container
// that has not started yet (pkg/kubelet/kubelet_pods.go: ContainerCreating, PodInitializing).
// Every other reason is a start failure, for example ErrImagePull, ImagePullBackOff,
// InvalidImageName, CreateContainerConfigError, CreateContainerError, RunContainerError or
// CrashLoopBackOff. A deny list of normal reasons stays correct when Kubernetes adds new
// failure reasons.
var normalWaitingReasons = map[string]bool{
	"":                  true,
	"ContainerCreating": true,
	"PodInitializing":   true,
}

// isFailingWaitState reports whether a container is waiting because it failed to start.
func isFailingWaitState(waiting *corev1.ContainerStateWaiting) bool {
	return waiting != nil && !normalWaitingReasons[waiting.Reason]
}

// schedulingFailure returns the PodScheduled condition when the scheduler could not place the pod.
// SchedulingGated is excluded on purpose: the pod is held back deliberately, which is not a failure.
func schedulingFailure(pod *corev1.Pod) *corev1.PodCondition {
	for i := range pod.Status.Conditions {
		cond := &pod.Status.Conditions[i]
		if cond.Type == corev1.PodScheduled && cond.Status == corev1.ConditionFalse &&
			(cond.Reason == corev1.PodReasonUnschedulable || cond.Reason == corev1.PodReasonSchedulerError) {
			return cond
		}
	}
	return nil
}
