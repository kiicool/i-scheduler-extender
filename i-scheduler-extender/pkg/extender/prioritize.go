package extender

import (
	"strings"

	v1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
	extenderv1 "k8s.io/kube-scheduler/extender/v1"
)

// Prioritize implements network traffic-aware prioritization
// It calculates scores based on network traffic between the current pod and pods already running on each node
func (ex *Extender) Prioritize(args extenderv1.ExtenderArgs) *extenderv1.HostPriorityList {
	// Initialize empty result list
	result := make(extenderv1.HostPriorityList, 0)

	// Check if args.Nodes is nil
	if args.Nodes == nil {
		klog.Error("nodes is nil in extender args")
		return &result
	}

	// Check if Items is empty
	if len(args.Nodes.Items) == 0 {
		klog.Error("no nodes available for prioritizing")
		return &result
	}

	// Get current pod name from args
	currentPodName := args.Pod.Name
	if currentPodName == "" {
		klog.Error("pod name is empty in extender args")
		return &result
	}

	klog.Infof("Calculating network traffic scores for pod: %s", currentPodName)

	// Calculate network traffic score for each node
	for _, node := range args.Nodes.Items {
		score := ex.calculateNetworkTrafficScore(node, currentPodName)

		klog.Infof("Node %s got score %d for pod %s", node.Name, score, currentPodName)

		result = append(result, extenderv1.HostPriority{
			Host:  node.Name,
			Score: score,
		})
	}

	return &result
}

// calculateNetworkTrafficScore calculates the network traffic score for a pod on a specific node
func (ex *Extender) calculateNetworkTrafficScore(node v1.Node, currentPod string) int64 {
	var totalTraffic float64

	// Get all pods running on the target node
	pods, err := ex.PodIndexer.ByIndex(NodeNameIndex, node.Name)
	if err != nil {
		klog.Errorf("Failed to list pods on node %s: %v", node.Name, err)
		return 0
	}

	// Get network neighbors of the current pod
	neighborServices := ex.Prometheus.GetNeighborServices(currentPod)
	if len(neighborServices) == 0 {
		klog.Infof("No network neighbors found for pod %s", currentPod)
		return 0
	}

	klog.Infof("Found %d neighbor services for pod %s: %v", len(neighborServices), currentPod, neighborServices)

	// Calculate traffic with each neighbor pod on the same node
	for _, obj := range pods {
		podOnNode, ok := obj.(*v1.Pod)
		if !ok {
			continue
		}
		// Skip if pod is not running
		if podOnNode.Status.Phase != v1.PodRunning {
			continue
		}

		podName := podOnNode.GetName()

		// Check if this pod is a network neighbor
		for _, neighborService := range neighborServices {
			if strings.HasPrefix(podName, neighborService) {
				// Calculate bidirectional traffic between current pod and this neighbor
				trafficScore := ex.Prometheus.CalculateTrafficScore(currentPod, podName)
				totalTraffic += trafficScore

				klog.Infof("Traffic between %s and %s: %f", currentPod, podName, trafficScore)
				break // Found neighbor, no need to check other services
			}
		}
	}

	// Convert traffic to score (higher traffic = higher score)
	// Scale the score to a reasonable range (0-100)
	score := int64(totalTraffic / 1000000) // Convert bytes to roughly MB scale
	if score > 100 {
		score = 100 // Cap at 100
	}

	klog.Infof("Total traffic score for pod %s on node %s: %d (raw traffic: %f)",
		currentPod, node.Name, score, totalTraffic)

	return score
}

// isNetmarksPod checks if the pod's labels match the 'app:netmarks-<serviceName>' pattern
func isNetmarksPod(label string) bool {
	if strings.HasPrefix(label, "netmarks-") {
		return true
	}
	return false
}
