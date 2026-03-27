package extender

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/api"
	prometheus_v1 "github.com/prometheus/client_golang/api/prometheus/v1"
	"github.com/prometheus/common/model"
	"k8s.io/klog/v2"
)

const (
	// Istio metrics queries
	IstioRequestTotal     = "istio_requests_total{pod=\"%s\"}"
	IstioRequestBytesSum  = "istio_request_bytes_sum{pod=\"%s\",source_app=\"%s\",destination_app=\"%s\"}"
	IstioResponseBytesSum = "istio_response_bytes_sum{pod=\"%s\",source_app=\"%s\",destination_app=\"%s\"}"
)

// PrometheusHandle wraps Prometheus client for network traffic analysis
type PrometheusHandle struct {
	client prometheus_v1.API
}

// NewPrometheusClient creates a new Prometheus client
func NewPrometheusClient(address string) (*PrometheusHandle, error) {
	client, err := api.NewClient(api.Config{Address: address})
	if err != nil {
		return nil, fmt.Errorf("failed to create prometheus client: %w", err)
	}

	return &PrometheusHandle{
		client: prometheus_v1.NewAPI(client),
	}, nil
}

// query executes a PromQL query and returns the result
func (p *PrometheusHandle) query(promQL string) (model.Value, error) {
	results, warnings, err := p.client.Query(context.Background(), promQL, time.Now())
	if len(warnings) > 0 {
		klog.Warningf("[NetworkTraffic Plugin] Warnings: %v", warnings)
	}

	return results, err
}

// ExtractFields extracts source_app and destination_app from Istio metric labels
func ExtractFields(input string) (string, string, bool) {
	pairs := strings.Split(input, ", ")
	var destinationApp, sourceApp string

	for _, pair := range pairs {
		kv := strings.Split(pair, "=")
		if len(kv) != 2 {
			continue
		}
		key := kv[0]
		value := strings.Trim(kv[1], "\"")

		// Check for the response_code
		if key == "response_code" && value != "200" {
			return "", "", false
		}

		if value != "unknown" {
			if key == "destination_app" {
				destinationApp = value
			} else if key == "source_app" {
				sourceApp = value
			}
		}
	}

	return destinationApp, sourceApp, true
}

// hasSuccessResponseCode checks if the response code is 200 (success)
func hasSuccessResponseCode(input string) bool {
	pairs := strings.Split(input, ", ")
	for _, pair := range pairs {
		kv := strings.Split(pair, "=")
		if len(kv) != 2 {
			continue
		}
		key := kv[0]
		value := strings.Trim(kv[1], "\"")

		// Check for the response_code
		if key == "response_code" && value == "200" {
			return true
		}
	}

	return false
}

// extractAppName extracts app name from pod name
// Assumes pod naming format: app-name-deployment-id
func extractAppName(podName string) string {
	pairs := strings.Split(podName, "-")
	if len(pairs) < 3 {
		return ""
	}

	return pairs[0] + "-" + pairs[1]
}

// GetIstioMetric calculates network traffic between two pods
func (p *PrometheusHandle) GetIstioMetric(isRequest bool, sourcePod, destinationPod string) float64 {
	var query string
	if isRequest {
		query = IstioRequestBytesSum
	} else {
		query = IstioResponseBytesSum
	}

	sourceApp, destinationApp := extractAppName(sourcePod), extractAppName(destinationPod)

	value, err := p.query(fmt.Sprintf(query, sourcePod, sourceApp, destinationApp))
	if err != nil {
		klog.Errorf("[NetworkTraffic Plugin] Error querying prometheus: %s", err.Error())
		return 0
	}

	nodeMeasure := value.(model.Vector)
	for _, res := range nodeMeasure {
		ok := hasSuccessResponseCode(res.String())

		if ok {
			if s, err := strconv.ParseFloat(res.Value.String(), 64); err == nil {
				return s
			}
		}
	}

	return 0
}

// GetNeighborServices finds services that communicate with the given pod
func (p *PrometheusHandle) GetNeighborServices(podName string) []string {
	value, err := p.query(fmt.Sprintf(IstioRequestTotal, podName))
	if err != nil {
		klog.Errorf("[NetworkTraffic Plugin] Error querying prometheus: %s", err.Error())
		return nil
	}

	nodeMeasure := value.(model.Vector)
	if len(nodeMeasure) == 0 {
		klog.Infof("[NetworkTraffic Plugin] Empty response. Response Len: %d", len(nodeMeasure))
		return nil
	}

	var queryResult []string
	for _, res := range nodeMeasure {
		destinationApp, sourceApp, ok := ExtractFields(res.String())
		if ok && destinationApp != "" && !strings.HasPrefix(podName, destinationApp) {
			queryResult = append(queryResult, destinationApp)
		}

		if ok && sourceApp != "" && !strings.HasPrefix(podName, sourceApp) {
			queryResult = append(queryResult, sourceApp)
		}
	}

	return queryResult
}

// CalculateTrafficScore calculates bidirectional traffic between two pods
func (p *PrometheusHandle) CalculateTrafficScore(pod1 string, pod2 string) float64 {
	requestByteSum := p.GetIstioMetric(true, pod1, pod2)
	klog.Infof("Request from %s to %s: %f", pod1, pod2, requestByteSum)

	responseByteSum := p.GetIstioMetric(false, pod2, pod1)
	klog.Infof("Response from %s to %s: %f", pod2, pod1, responseByteSum)

	return requestByteSum + responseByteSum
}
