package gh

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-github/v57/github"
	corev1 "k8s.io/api/core/v1"
)

func podData(name string) *PodIssueData {
	return &PodIssueData{
		Workload: webDeployment, PodName: name, Namespace: "default",
		ClusterName: "test-cluster", Issues: []string{"x"}, Pod: &corev1.Pod{},
	}
}

func TestIssueBodyAndCommentCarryThePodMarker(t *testing.T) {
	c := &Client{}
	if body := c.generateIssueBody(podData("web-1")); !strings.Contains(body, "<!-- sre-agent:pod=default/web-1 -->") {
		t.Error("issue body is missing the pod marker")
	}
}

// newTestClient returns a Client that talks to a fake GitHub API.
func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	gh := github.NewClient(nil)
	gh.BaseURL, _ = url.Parse(server.URL + "/")
	return &Client{client: gh, owner: "o", repo: "r", ctx: context.Background()}
}

func comment(body string) string { return fmt.Sprintf(`{"body": %q}`, body) }

func TestPodAlreadyReported(t *testing.T) {
	calls := 0
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "", "1": // first page: no marker, more pages follow
			w.Header().Set("Link", fmt.Sprintf(`<http://%s/repos/o/r/issues/7/comments?page=2>; rel="next"`, r.Host))
			fmt.Fprintf(w, "[%s]", comment("unrelated"))
		default: // second page holds the marker of web-3
			fmt.Fprintf(w, "[%s]", comment(podMarker(podData("web-3"))+"\n## Another pod is affected"))
		}
	})
	issue := &github.Issue{Number: github.Int(7), Body: github.String("desc " + podMarker(podData("web-1")))}

	t.Run("pod in the description needs no API call", func(t *testing.T) {
		calls = 0
		got, err := c.PodAlreadyReported(issue, podData("web-1"))
		if err != nil || !got || calls != 0 {
			t.Errorf("got=%v err=%v calls=%d", got, err, calls)
		}
	})
	t.Run("pod in a comment on a later page is found", func(t *testing.T) {
		got, err := c.PodAlreadyReported(issue, podData("web-3"))
		if err != nil || !got {
			t.Errorf("got=%v err=%v", got, err)
		}
	})
	t.Run("unknown pod is not reported", func(t *testing.T) {
		got, err := c.PodAlreadyReported(issue, podData("web-9"))
		if err != nil || got {
			t.Errorf("got=%v err=%v", got, err)
		}
	})
	t.Run("a pod whose name is a prefix does not match", func(t *testing.T) {
		got, _ := c.PodAlreadyReported(issue, podData("web-"))
		if got {
			t.Error("web- must not match web-1 or web-3")
		}
	})
}

func TestPodAlreadyReportedReturnsAPIErrors(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
	})
	if _, err := c.PodAlreadyReported(&github.Issue{Number: github.Int(7)}, podData("web-1")); err == nil {
		t.Error("expected an error")
	}
}
