package k8s

import (
	"encoding/json"

	corev1 "k8s.io/api/core/v1"
)

// DescribePod returns the pod's full spec and status as a JSON string.
func DescribePod(pod *corev1.Pod) (string, error) {
	data, err := json.MarshalIndent(pod, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}
