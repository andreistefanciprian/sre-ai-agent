package k8s

import (
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func imagePullPod(name string) *corev1.Pod {
	pod := newPod(name, ownedBy("ReplicaSet", "web-586dcb865b"), nil)
	pod.Status = corev1.PodStatus{
		Phase: corev1.PodPending,
		ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "app",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "back-off pulling image"}},
		}},
	}
	return pod
}

func TestDetectPodIssuesImagePullInPendingPod(t *testing.T) {
	pm := &PodMonitor{logger: NewLogger(LogLevelError)}
	issues := pm.detectPodIssues(imagePullPod("web-1"))
	if len(issues) != 1 {
		t.Fatalf("expected 1 issue, got %v", issues)
	}
	if want := "Container 'app' not ready: ImagePullBackOff - back-off pulling image"; issues[0] != want {
		t.Errorf("got %q, want %q", issues[0], want)
	}
}

func TestDetectPodIssuesPendingPodWithoutProblem(t *testing.T) {
	pod := newPod("web-1", nil, nil)
	pod.Status = corev1.PodStatus{
		Phase: corev1.PodPending,
		ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "app",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}},
		}},
	}
	pm := &PodMonitor{logger: NewLogger(LogLevelError)}
	if issues := pm.detectPodIssues(pod); len(issues) != 0 {
		t.Errorf("expected no issues for a young pod that is creating, got %v", issues)
	}
}

type fakeReporter struct {
	resolved []Workload
}

func (f *fakeReporter) IsEnabled() bool { return true }
func (f *fakeReporter) ReportPodIssueWithAnalysis(Workload, string, []string, time.Duration, *corev1.Pod, string, []string) error {
	return nil
}
func (f *fakeReporter) ResolvePodIssue(w Workload, _ time.Duration) error {
	f.resolved = append(f.resolved, w)
	return nil
}

func newTestMonitor(reporter PodIssueReporter) *PodMonitor {
	logger := NewLogger(LogLevelError)
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
		Name: "web-586dcb865b", Namespace: "default", OwnerReferences: ownedBy("Deployment", "web"),
	}}
	return &PodMonitor{
		problemPods:     make(map[string]*PodIssue),
		issueWaitPeriod: time.Hour, // timers never fire during the test
		logger:          logger,
		issueReporter:   reporter,
		resolver:        NewWorkloadResolver(fake.NewSimpleClientset(rs), logger),
	}
}

func healthy(pod *corev1.Pod) *corev1.Pod {
	fixed := pod.DeepCopy()
	fixed.Status = corev1.PodStatus{Phase: corev1.PodRunning}
	return fixed
}

func TestIssueClosesOnlyWhenLastPodOfWorkloadRecovers(t *testing.T) {
	reporter := &fakeReporter{}
	pm := newTestMonitor(reporter)

	podA, podB := imagePullPod("web-586dcb865b-a"), imagePullPod("web-586dcb865b-b")
	pm.trackPodIssues(podA)
	pm.trackPodIssues(podB)

	want := Workload{Namespace: "default", Kind: "Deployment", Name: "web"}
	for _, issue := range pm.problemPods {
		if issue.Workload != want {
			t.Fatalf("pod %s tracked under %+v, want %+v", issue.PodKey, issue.Workload, want)
		}
	}

	pm.trackPodIssues(healthy(podA))
	if len(reporter.resolved) != 0 {
		t.Fatalf("issue closed while pod b is still failing: %v", reporter.resolved)
	}

	pm.trackPodIssues(healthy(podB))
	if len(reporter.resolved) != 1 || reporter.resolved[0] != want {
		t.Fatalf("expected the workload issue to be closed once, got %v", reporter.resolved)
	}
}

func TestDeletingPodsClosesIssueOnlyAfterTheLastOne(t *testing.T) {
	reporter := &fakeReporter{}
	pm := newTestMonitor(reporter)

	podA, podB := imagePullPod("web-586dcb865b-a"), imagePullPod("web-586dcb865b-b")
	pm.trackPodIssues(podA)
	pm.trackPodIssues(podB)

	pm.handlePodDelete(podA)
	if len(reporter.resolved) != 0 {
		t.Fatalf("issue closed while pod b still exists: %v", reporter.resolved)
	}
	pm.handlePodDelete(podB)
	if len(reporter.resolved) != 1 {
		t.Fatalf("expected the issue to be closed after the last pod was deleted, got %v", reporter.resolved)
	}
}

func TestDeletingHealthyPodDoesNotCloseIssue(t *testing.T) {
	reporter := &fakeReporter{}
	pm := newTestMonitor(reporter)

	pm.trackPodIssues(imagePullPod("web-586dcb865b-bad"))
	pm.handlePodDelete(healthy(imagePullPod("web-586dcb865b-good")))

	if len(reporter.resolved) != 0 {
		t.Fatalf("deleting a healthy replica closed the workload issue: %v", reporter.resolved)
	}
}

func podWithWaiting(reason string) *corev1.Pod {
	pod := newPod("p", nil, nil)
	pod.Status = corev1.PodStatus{
		Phase: corev1.PodPending,
		ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "app",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: "details"}},
		}},
	}
	return pod
}

func TestFailingWaitReasonsAreDetectedInPendingPods(t *testing.T) {
	// Kubelet start failures (pkg/kubelet: images/types.go, kuberuntime_container.go, sync_result.go)
	failures := []string{
		"ErrImagePull", "ImagePullBackOff", "ImageInspectError", "ErrImageNeverPull", "InvalidImageName",
		"CreateContainerConfigError", "CreateContainerError", "RunContainerError",
		"PreCreateHookError", "PreStartHookError", "PostStartHookError",
		"CrashLoopBackOff",
	}
	pm := &PodMonitor{logger: NewLogger(LogLevelError)}
	for _, reason := range failures {
		t.Run(reason, func(t *testing.T) {
			issues := pm.detectPodIssues(podWithWaiting(reason))
			if len(issues) != 1 {
				t.Fatalf("expected 1 issue, got %v", issues)
			}
			if want := "Container 'app' not ready: " + reason + " - details"; issues[0] != want {
				t.Errorf("got %q, want %q", issues[0], want)
			}
		})
	}
}

func TestNormalWaitReasonsAreNotReported(t *testing.T) {
	pm := &PodMonitor{logger: NewLogger(LogLevelError)}
	for _, reason := range []string{"ContainerCreating", "PodInitializing", ""} {
		t.Run("reason="+reason, func(t *testing.T) {
			if issues := pm.detectPodIssues(podWithWaiting(reason)); len(issues) != 0 {
				t.Errorf("expected no issues, got %v", issues)
			}
		})
	}
}

func TestInitContainerStartFailureIsReported(t *testing.T) {
	pod := newPod("p", nil, nil)
	pod.Status = corev1.PodStatus{
		Phase: corev1.PodPending,
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name: "migrate",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
				Reason: "CreateContainerConfigError", Message: `configmap "db" not found`}},
		}},
	}
	pm := &PodMonitor{logger: NewLogger(LogLevelError)}
	issues := pm.detectPodIssues(pod)
	want := `Init container 'migrate' not ready: CreateContainerConfigError - configmap "db" not found`
	if len(issues) != 1 || issues[0] != want {
		t.Errorf("got %v, want [%q]", issues, want)
	}
}

func TestUnschedulablePodIsExplainedAfterGracePeriod(t *testing.T) {
	scheduled := func(reason string, age time.Duration) *corev1.Pod {
		pod := newPod("p", nil, nil)
		pod.CreationTimestamp = metav1.NewTime(time.Now().Add(-age))
		pod.Status = corev1.PodStatus{
			Phase: corev1.PodPending,
			Conditions: []corev1.PodCondition{{
				Type: corev1.PodScheduled, Status: corev1.ConditionFalse,
				Reason: reason, Message: "0/1 nodes are available: Insufficient cpu.",
			}},
		}
		return pod
	}
	pm := &PodMonitor{logger: NewLogger(LogLevelError)}

	t.Run("unschedulable for more than a minute", func(t *testing.T) {
		issues := pm.detectPodIssues(scheduled("Unschedulable", 2*time.Minute))
		if len(issues) != 2 {
			t.Fatalf("expected pending + scheduling issue, got %v", issues)
		}
		want := "Pod cannot be scheduled: Unschedulable - 0/1 nodes are available: Insufficient cpu."
		if issues[1] != want {
			t.Errorf("got %q, want %q", issues[1], want)
		}
	})
	t.Run("unschedulable for a few seconds is ignored", func(t *testing.T) {
		if issues := pm.detectPodIssues(scheduled("Unschedulable", 10*time.Second)); len(issues) != 0 {
			t.Errorf("expected no issues, got %v", issues)
		}
	})
	t.Run("scheduling gated is not a failure", func(t *testing.T) {
		issues := pm.detectPodIssues(scheduled("SchedulingGated", 2*time.Minute))
		if len(issues) != 1 { // only the generic pending issue
			t.Errorf("expected only the pending issue, got %v", issues)
		}
	})
}
