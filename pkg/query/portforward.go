package query

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
)

// DisableWebsocketsEnvVar, when set to a truthy value (e.g. "true" or "1"),
// forces port forwarding to use plain SPDY only, as before Kubernetes 1.31
// deprecated it in favour of WebSockets.
const DisableWebsocketsEnvVar = "KUBECTL_COST_DISABLE_WEBSOCKETS"

type PortForwardQuerier struct {
	baseQueryURL string
	stopCh       chan struct{}
}

// newPortForwardDialer returns the dialer used to reach the pod's portforward
// subresource. Like kubectl, it first tries SPDY tunneled over WebSockets,
// which Kubernetes 1.31+ expects, and falls back to plain SPDY when the
// WebSocket upgrade fails or a proxy does not support it, so older clusters
// keep working. With disableWebsockets it uses plain SPDY only.
func newPortForwardDialer(restConfig *rest.Config, reqURL *url.URL, disableWebsockets bool) (httpstream.Dialer, error) {
	transport, upgrader, err := spdy.RoundTripperFor(restConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create round tripper for rest config: %s", err)
	}
	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, http.MethodPost, reqURL)
	if disableWebsockets {
		slog.Debug("port forwarding over SPDY only", "env", DisableWebsocketsEnvVar)
		return dialer, nil
	}

	tunnelingDialer, err := portforward.NewSPDYOverWebsocketDialer(reqURL, restConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create websocket dialer: %s", err)
	}
	return portforward.NewFallbackDialer(tunnelingDialer, dialer, func(err error) bool {
		return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
	}), nil
}

func CreatePortForwardForService(restConfig *rest.Config, namespace, serviceName string, servicePort int, ctx context.Context) (*PortForwardQuerier, error) {
	// First: find a pod to port forward to
	svc, pods, err := getServicePods(restConfig, namespace, serviceName, ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get service pods: %s", err)
	}
	if len(pods.Items) == 0 {
		return nil, fmt.Errorf("no pods for service %s in namespace %s", serviceName, namespace)
	}

	// It's possible that there can be pods matching the service which are in a
	// non-Ready (e.g. Error, Completed) state. Make sure we select a Ready pod.
	var podToForward *corev1.Pod
	for _, pod := range pods.Items {
		pod := pod
		slog.Debug("checking pod readiness", "pod", pod.Name)
		if isPodReady(&pod) {
			podToForward = &pod
			break
		}
	}

	if podToForward == nil {
		return nil, fmt.Errorf("couldn't find a Pod which is Ready to serve the query")
	}

	targetPort := resolveTargetPort(svc, podToForward, servicePort)
	slog.Debug("selected pod to forward", "pod", podToForward.Name, "port", targetPort)

	// Second: build the port forwarding config
	// https://stackoverflow.com/questions/59027739/upgrading-connection-error-in-port-forwarding-via-client-go
	clientset, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to make clientset: %w", err)
	}
	reqURL := clientset.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(podToForward.Name).
		SubResource("portforward").URL()

	readyCh := make(chan struct{})
	stopCh := make(chan struct{}, 1)

	disableWebsockets, _ := strconv.ParseBool(os.Getenv(DisableWebsocketsEnvVar))
	dialer, err := newPortForwardDialer(restConfig, reqURL, disableWebsockets)
	if err != nil {
		return nil, err
	}

	fw, err := portforward.New(
		dialer,
		[]string{fmt.Sprintf("%d:%d", 0, targetPort)},
		stopCh,
		readyCh,
		io.Discard,
		io.Discard,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create portfoward: %s", err)
	}

	// Third: port forward
	errCh := make(chan error, 1)
	go func() {
		errCh <- fw.ForwardPorts()
	}()

	// Fourth: wait until the port forward is ready, fails, or we hit a timeout.
	select {
	case <-readyCh:
	case err := <-errCh:
		if err == nil {
			return nil, fmt.Errorf("port forward ended before becoming ready")
		}
		return nil, fmt.Errorf("failed to port forward: %w", err)
	case <-time.After(15 * time.Second):
		close(stopCh)
		return nil, fmt.Errorf("timed out (15 sec) trying to port forward")
	}

	// Confirm that we've port forwarded and allows us to discover the local forwarded port.
	// Because we specified port 0, we will have used a random, previously unused port.
	ports, err := fw.GetPorts()
	if err != nil {
		return nil, fmt.Errorf("failed to get list of forwarded ports: %s", err)
	}
	if len(ports) == 0 {
		return nil, fmt.Errorf("unexpected error: no ports forwarded")
	}

	baseQueryURL := fmt.Sprintf("http://localhost:%d", ports[0].Local)
	slog.Debug("Port-forward set up", "url", baseQueryURL)

	return &PortForwardQuerier{
		baseQueryURL: baseQueryURL,
		stopCh:       stopCh,
	}, nil
}

// Stop ends the port forward session.
func (pfq *PortForwardQuerier) Stop() {
	pfq.baseQueryURL = ""
	close(pfq.stopCh)
}

// queryGet relies on a live port-forward session to execute a GET request
// against a forwarded service at the given path with the given params.
func (pfq *PortForwardQuerier) queryGet(ctx context.Context, path string, params map[string]string) ([]byte, error) {
	if pfq.baseQueryURL == "" {
		return nil, fmt.Errorf("base port-forward URL must be non-empty")
	}

	fullPath, err := url.JoinPath(pfq.baseQueryURL, path)
	if err != nil {
		return nil, fmt.Errorf("joining paths (%s, %s): %s", pfq.baseQueryURL, path, err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		"GET",
		fullPath,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create base query request: %s", err)
	}
	q := req.URL.Query()
	for key, val := range params {
		q.Add(key, val)
	}
	req.URL.RawQuery = q.Encode()

	slog.Debug("Executing GET", "url", req.URL.String())

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to GET %s: %s", fullPath, err)
	}

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s response body: %s", fullPath, err)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("received non-200 status code %d and data: %s", resp.StatusCode, body)
	}

	return body, nil
}

func (pfq *PortForwardQuerier) queryPost(ctx context.Context, path string, params map[string]string, headers map[string]string, body []byte) ([]byte, error) {
	if pfq.baseQueryURL == "" {
		return nil, fmt.Errorf("base port-forward URL must be non-empty")
	}

	fullPath, err := url.JoinPath(pfq.baseQueryURL, path)
	if err != nil {
		return nil, fmt.Errorf("joining paths (%s, %s): %s", pfq.baseQueryURL, path, err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		"POST",
		fullPath,
		bytes.NewReader(body),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create base query request: %s", err)
	}
	q := req.URL.Query()
	for key, val := range params {
		q.Add(key, val)
	}
	req.URL.RawQuery = q.Encode()

	for k, v := range headers {
		req.Header.Add(k, v)
	}

	slog.Debug("Executing POST", "url", req.URL.String())

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to POST %s: %s", fullPath, err)
	}

	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s response body: %s", fullPath, err)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("received non-200 status code %d and data: %s", resp.StatusCode, respBody)
	}

	return respBody, nil
}

// reference: https://stackoverflow.com/questions/41545123/how-to-get-pods-under-the-service-with-client-go-the-client-library-of-kubernete
func getServicePods(restConfig *rest.Config, namespace, serviceName string, ctx context.Context) (*corev1.Service, *corev1.PodList, error) {
	clientset, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to make clientset: %s", err)
	}

	svc, err := clientset.CoreV1().Services(namespace).Get(ctx, serviceName, metav1.GetOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get service %s in namespace %s: %s", serviceName, namespace, err)
	}

	labelSet := labels.Set(svc.Spec.Selector)
	labelSelector := labelSet.AsSelector().String()

	pods, err := clientset.CoreV1().
		Pods(namespace).
		List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get pods in namespace %s for label selector %s: %s", namespace, labelSelector, err)
	}

	return svc, pods, nil
}

// resolveTargetPort returns the pod port behind a service port, as port
// forwarding goes directly to the pod. It falls back to the service port if the
// service does not say, or names a port the pod does not have.
func resolveTargetPort(svc *corev1.Service, pod *corev1.Pod, servicePort int) int {
	for _, port := range svc.Spec.Ports {
		if int(port.Port) != servicePort {
			continue
		}
		if port.TargetPort.Type == intstr.Int {
			if port.TargetPort.IntVal > 0 {
				return int(port.TargetPort.IntVal)
			}
			return servicePort
		}
		for _, container := range pod.Spec.Containers {
			for _, containerPort := range container.Ports {
				if containerPort.Name == port.TargetPort.StrVal {
					return int(containerPort.ContainerPort)
				}
			}
		}
	}
	return servicePort
}
