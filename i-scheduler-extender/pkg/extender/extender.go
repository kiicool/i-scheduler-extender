package extender

import (
	"log"
	"os"
	"path/filepath"

	v1 "k8s.io/api/core/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	listerv1 "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/tools/clientcmd"
)

const (
	Label             = "priority.lixueduan.com"
	PrometheusAddress = "http://localhost:9090" // Default Prometheus address
	NodeNameIndex     = "spec.nodeName"
)

type Extender struct {
	ClientSet  kubernetes.Interface
	Prometheus *PrometheusHandle
	PodLister  listerv1.PodLister
	PodIndexer cache.Indexer
}

func NewExtender() *Extender {
	clientset, err := NewClient()
	if err != nil {
		log.Fatalf("failed to create k8s clientset: %v", err)
	}

	// Initialize Prometheus client
	prometheusClient, err := NewPrometheusClient(PrometheusAddress)
	if err != nil {
		log.Fatalf("failed to create prometheus client: %v", err)
	}

	informerFactory := informers.NewSharedInformerFactory(clientset, 0)
	podInformer := informerFactory.Core().V1().Pods()

	// Add indexer
	err = podInformer.Informer().AddIndexers(cache.Indexers{
		NodeNameIndex: func(obj interface{}) ([]string, error) {
			pod, ok := obj.(*v1.Pod)
			if !ok {
				return []string{}, nil
			}
			if len(pod.Spec.NodeName) == 0 {
				return []string{}, nil
			}
			return []string{pod.Spec.NodeName}, nil
		},
	})
	if err != nil {
		log.Fatalf("failed to add indexer: %v", err)
	}

	podLister := podInformer.Lister()
	podIndexer := podInformer.Informer().GetIndexer()

	// Start informers
	stopCh := make(chan struct{})
	informerFactory.Start(stopCh)
	informerFactory.WaitForCacheSync(stopCh)

	return &Extender{
		ClientSet:  clientset,
		Prometheus: prometheusClient,
		PodLister:  podLister,
		PodIndexer: podIndexer,
	}
}

// NewClient connects to an API server.
func NewClient() (kubernetes.Interface, error) {
	kubeConfig := os.Getenv("KUBECONFIG")
	if kubeConfig == "" {
		kubeConfig = filepath.Join(os.Getenv("HOME"), ".kube", "config")
	}
	config, err := rest.InClusterConfig()
	if err != nil {
		config, err = clientcmd.BuildConfigFromFlags("", kubeConfig)
		if err != nil {
			return nil, err
		}
	}
	client, err := kubernetes.NewForConfig(config)
	return client, err
}
