package gh

import (
	"testing"
	"time"

	"github.com/andreistefanciprian/sre-ai-agent/internal/k8s"
	"github.com/google/go-github/v57/github"
	corev1 "k8s.io/api/core/v1"
)

type fakeIssueManager struct {
	created, commented []string // pod names
	closed             []int
	existing           *github.Issue
	podReported        bool // answer of PodAlreadyReported
}

func (f *fakeIssueManager) CreateIssue(d *PodIssueData) (*github.Issue, error) {
	f.created = append(f.created, d.PodName)
	return &github.Issue{Number: github.Int(42)}, nil
}
func (f *fakeIssueManager) FindExistingIssue(k8s.Workload, string) (*github.Issue, error) {
	return f.existing, nil
}
func (f *fakeIssueManager) AddUpdateComment(_ int, d *PodIssueData) error {
	f.commented = append(f.commented, d.PodName)
	return nil
}
func (f *fakeIssueManager) PodAlreadyReported(*github.Issue, *PodIssueData) (bool, error) {
	return f.podReported, nil
}
func (f *fakeIssueManager) CloseIssue(n int, _ string) error {
	f.closed = append(f.closed, n)
	return nil
}

var webDeployment = k8s.Workload{Namespace: "default", Kind: "Deployment", Name: "web"}

func report(t *testing.T, r *IssueReporter, w k8s.Workload, pod string) {
	t.Helper()
	if err := r.ReportPodIssueWithAnalysis(w, pod, []string{"x"}, time.Minute, &corev1.Pod{}, "", nil); err != nil {
		t.Fatal(err)
	}
}

func TestTwoPodsOfOneWorkloadShareOneIssue(t *testing.T) {
	m := &fakeIssueManager{}
	r := NewIssueReporter(m, "test-cluster")

	report(t, r, webDeployment, "web-586dcb865b-nv4vz")
	report(t, r, webDeployment, "web-586dcb865b-zmgs8")

	if len(m.created) != 1 || m.created[0] != "web-586dcb865b-nv4vz" {
		t.Errorf("expected one issue created for the first pod, got %v", m.created)
	}
	if len(m.commented) != 1 || m.commented[0] != "web-586dcb865b-zmgs8" {
		t.Errorf("expected the second pod to be added as a comment, got %v", m.commented)
	}
}

func TestDifferentWorkloadsGetSeparateIssues(t *testing.T) {
	m := &fakeIssueManager{}
	r := NewIssueReporter(m, "test-cluster")

	report(t, r, webDeployment, "web-1")
	report(t, r, k8s.Workload{Namespace: "default", Kind: "Deployment", Name: "api"}, "api-1")

	if len(m.created) != 2 {
		t.Errorf("expected 2 issues, got %v", m.created)
	}
}

func TestExistingGitHubIssueIsReusedAfterRestart(t *testing.T) {
	m := &fakeIssueManager{existing: &github.Issue{Number: github.Int(7)}}
	r := NewIssueReporter(m, "test-cluster")

	report(t, r, webDeployment, "web-1")

	if len(m.created) != 0 || len(m.commented) != 1 {
		t.Errorf("expected comment on existing issue, created=%v commented=%v", m.created, m.commented)
	}
}

func TestPodAlreadyInExistingIssueIsNotCommentedAgain(t *testing.T) {
	m := &fakeIssueManager{existing: &github.Issue{Number: github.Int(7)}, podReported: true}
	r := NewIssueReporter(m, "test-cluster")

	report(t, r, webDeployment, "web-1")

	if len(m.created) != 0 || len(m.commented) != 0 {
		t.Errorf("expected nothing to be posted, created=%v commented=%v", m.created, m.commented)
	}
	if n, ok := r.GetIssueNumber(webDeployment); !ok || n != 7 {
		t.Errorf("expected issue 7 to be cached, got %d %v", n, ok)
	}
}

func TestResolveClosesWorkloadIssueAndForgetsIt(t *testing.T) {
	m := &fakeIssueManager{}
	r := NewIssueReporter(m, "test-cluster")
	report(t, r, webDeployment, "web-1")

	if err := r.ResolvePodIssue(webDeployment, time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(m.closed) != 1 || m.closed[0] != 42 {
		t.Errorf("expected issue 42 to be closed, got %v", m.closed)
	}
	if _, ok := r.GetIssueNumber(webDeployment); ok {
		t.Error("closed issue should be removed from the cache")
	}
}

func TestIssueTitleIsStablePerWorkload(t *testing.T) {
	c := &Client{}
	a := c.generateIssueTitle(&PodIssueData{Workload: webDeployment, PodName: "web-1", ClusterName: "test-cluster", Issues: []string{"Pending for 1m15s"}})
	b := c.generateIssueTitle(&PodIssueData{Workload: webDeployment, PodName: "web-2", ClusterName: "test-cluster", Issues: []string{"Pending for 1m29s", "other"}})
	if a != b {
		t.Errorf("titles differ: %q vs %q", a, b)
	}
	if want := "[test-cluster] Workload Issue: default/Deployment/web"; a != want {
		t.Errorf("got %q, want %q", a, want)
	}
}
