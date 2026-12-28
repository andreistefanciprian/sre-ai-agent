package k8s

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func ownedBy(kind, name string) []metav1.OwnerReference {
	isController := true
	return []metav1.OwnerReference{{Kind: kind, Name: name, Controller: &isController}}
}

func newPod(name string, owners []metav1.OwnerReference, labels map[string]string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: name, Namespace: "default", OwnerReferences: owners, Labels: labels,
		CreationTimestamp: metav1.Now(),
	}}
}

func TestWorkloadResolverResolve(t *testing.T) {
	rsOwnedByDeployment := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
		Name: "web-586dcb865b", Namespace: "default", OwnerReferences: ownedBy("Deployment", "web"),
	}}
	rsOwnedByRollout := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
		Name: "canary-7d9f", Namespace: "default", OwnerReferences: ownedBy("Rollout", "canary"),
	}}
	orphanRS := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "orphan-abc", Namespace: "default"}}

	tests := []struct {
		name string
		pod  *corev1.Pod
		want Workload
	}{
		{
			name: "replicas of a deployment resolve to the deployment (first replica)",
			pod:  newPod("web-586dcb865b-nv4vz", ownedBy("ReplicaSet", "web-586dcb865b"), nil),
			want: Workload{Namespace: "default", Kind: "Deployment", Name: "web"},
		},
		{
			name: "replicas of a deployment resolve to the deployment (second replica)",
			pod:  newPod("web-586dcb865b-zmgs8", ownedBy("ReplicaSet", "web-586dcb865b"), nil),
			want: Workload{Namespace: "default", Kind: "Deployment", Name: "web"},
		},
		{
			name: "replicaset owned by another controller keeps that controller",
			pod:  newPod("canary-7d9f-x", ownedBy("ReplicaSet", "canary-7d9f"), nil),
			want: Workload{Namespace: "default", Kind: "Rollout", Name: "canary"},
		},
		{
			name: "replicaset without owner is its own workload",
			pod:  newPod("orphan-abc-x", ownedBy("ReplicaSet", "orphan-abc"), nil),
			want: Workload{Namespace: "default", Kind: "ReplicaSet", Name: "orphan-abc"},
		},
		{
			name: "statefulset pod",
			pod:  newPod("db-0", ownedBy("StatefulSet", "db"), nil),
			want: Workload{Namespace: "default", Kind: "StatefulSet", Name: "db"},
		},
		{
			name: "job pod",
			pod:  newPod("migrate-xyz", ownedBy("Job", "migrate"), nil),
			want: Workload{Namespace: "default", Kind: "Job", Name: "migrate"},
		},
		{
			name: "bare pod is its own workload",
			pod:  newPod("lonely", nil, nil),
			want: Workload{Namespace: "default", Kind: "Pod", Name: "lonely"},
		},
		{
			name: "missing replicaset falls back to stripping the pod-template-hash",
			pod: newPod("gone-5c8d-x", ownedBy("ReplicaSet", "gone-5c8d"),
				map[string]string{"pod-template-hash": "5c8d"}),
			want: Workload{Namespace: "default", Kind: "Deployment", Name: "gone"},
		},
		{
			name: "missing replicaset without hash label stays a replicaset",
			pod:  newPod("gone-5c8d-x", ownedBy("ReplicaSet", "gone-5c8d"), nil),
			want: Workload{Namespace: "default", Kind: "ReplicaSet", Name: "gone-5c8d"},
		},
	}

	resolver := NewWorkloadResolver(
		fake.NewSimpleClientset(rsOwnedByDeployment, rsOwnedByRollout, orphanRS),
		NewLogger(LogLevelError),
	)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolver.Resolve(context.Background(), tt.pod); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWorkloadKey(t *testing.T) {
	w := Workload{Namespace: "default", Kind: "Deployment", Name: "web"}
	if got := w.Key(); got != "default/Deployment/web" {
		t.Errorf("Key() = %q", got)
	}
	if got := w.String(); got != "Deployment/web" {
		t.Errorf("String() = %q", got)
	}
}
