package k8s

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Workload identifies the controller a pod belongs to (for example a Deployment).
// Pods of the same workload are reported together instead of one by one.
type Workload struct {
	Namespace string
	Kind      string // "Deployment", "StatefulSet", "DaemonSet", "Job", ... or "Pod" for bare pods
	Name      string
}

// Key returns a stable identifier such as "default/Deployment/web".
func (w Workload) Key() string {
	return fmt.Sprintf("%s/%s/%s", w.Namespace, w.Kind, w.Name)
}

// String returns a short form such as "Deployment/web".
func (w Workload) String() string {
	return fmt.Sprintf("%s/%s", w.Kind, w.Name)
}

// WorkloadResolver maps pods to their owning workload by following ownerReferences.
// A ReplicaSet is not a useful grouping unit (its name changes on every rollout),
// so it is resolved one level further to its own controller, usually a Deployment.
type WorkloadResolver struct {
	clientset kubernetes.Interface
	logger    *Logger

	mu sync.Mutex
	// ReplicaSet "namespace/name" -> owning workload. Only successful lookups are stored.
	replicaSets map[string]Workload
}

// NewWorkloadResolver creates a resolver. It needs read access (get) to replicasets.
func NewWorkloadResolver(clientset kubernetes.Interface, logger *Logger) *WorkloadResolver {
	return &WorkloadResolver{
		clientset:   clientset,
		logger:      logger,
		replicaSets: make(map[string]Workload),
	}
}

// Resolve returns the workload that owns the pod.
// A pod without a controller is its own workload.
func (r *WorkloadResolver) Resolve(ctx context.Context, pod *corev1.Pod) Workload {
	ref := metav1.GetControllerOf(pod)
	if ref == nil {
		return Workload{Namespace: pod.Namespace, Kind: "Pod", Name: pod.Name}
	}
	if ref.Kind != "ReplicaSet" {
		return Workload{Namespace: pod.Namespace, Kind: ref.Kind, Name: ref.Name}
	}
	return r.resolveReplicaSet(ctx, pod, ref.Name)
}

func (r *WorkloadResolver) resolveReplicaSet(ctx context.Context, pod *corev1.Pod, rsName string) Workload {
	cacheKey := pod.Namespace + "/" + rsName

	r.mu.Lock()
	cached, ok := r.replicaSets[cacheKey]
	r.mu.Unlock()
	if ok {
		return cached
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	rs, err := r.clientset.AppsV1().ReplicaSets(pod.Namespace).Get(ctx, rsName, metav1.GetOptions{})
	if err != nil {
		// The ReplicaSet may be gone already, or we may lack RBAC permission to read it.
		// Fall back to a naming convention so grouping still works.
		r.logger.Warn("Could not read ReplicaSet %s, falling back to name parsing: %v", cacheKey, err)
		return fallbackWorkload(pod, rsName)
	}

	workload := Workload{Namespace: pod.Namespace, Kind: "ReplicaSet", Name: rsName}
	if owner := metav1.GetControllerOf(rs); owner != nil {
		workload = Workload{Namespace: pod.Namespace, Kind: owner.Kind, Name: owner.Name}
	}

	r.mu.Lock()
	r.replicaSets[cacheKey] = workload
	r.mu.Unlock()
	return workload
}

// fallbackWorkload assumes the Deployment naming convention: the ReplicaSet is named
// "<deployment>-<pod-template-hash>". This is wrong for ReplicaSets owned by other
// controllers (for example Argo Rollouts), which is why it is only a fallback.
func fallbackWorkload(pod *corev1.Pod, rsName string) Workload {
	hash := pod.Labels["pod-template-hash"]
	if hash != "" && strings.HasSuffix(rsName, "-"+hash) {
		return Workload{Namespace: pod.Namespace, Kind: "Deployment", Name: strings.TrimSuffix(rsName, "-"+hash)}
	}
	return Workload{Namespace: pod.Namespace, Kind: "ReplicaSet", Name: rsName}
}
