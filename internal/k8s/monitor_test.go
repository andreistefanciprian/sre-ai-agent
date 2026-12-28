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
