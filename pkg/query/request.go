package query

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"k8s.io/client-go/kubernetes"
)

// ErrNoData is returned (possibly wrapped) when the API answers successfully
// but has no data for the query.
var ErrNoData = errors.New("no data returned for the query")

// get executes a GET request against the backend, by proxying through the
// Kubernetes API server if UseProxy is set and over the port forward if not.
func (o *QueryBackendOptions) get(ctx context.Context, path string, params map[string]string) ([]byte, error) {
	if o.UseProxy {
		clientset, err := kubernetes.NewForConfig(o.restConfig)
		if err != nil {
			return nil, fmt.Errorf("failed to create clientset for proxied query: %w", err)
		}

		body, err := clientset.CoreV1().Services(o.KubecostNamespace).ProxyGet("", o.ServiceName, strconv.Itoa(o.ServicePort), path, params).DoRaw(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to proxy get %s: %w; data: %s", path, err, body)
		}
		return body, nil
	}

	if o.pfQuerier == nil {
		return nil, fmt.Errorf("no port forward has been set up")
	}
	body, err := o.pfQuerier.queryGet(ctx, path, params)
	if err != nil {
		return nil, fmt.Errorf("failed to port forward query: %w", err)
	}
	return body, nil
}

// post executes a POST request against the backend. Proxying is not supported.
func (o *QueryBackendOptions) post(ctx context.Context, path string, params map[string]string, body []byte) ([]byte, error) {
	if o.UseProxy {
		return nil, fmt.Errorf("spec cost does not yet support using proxy to query due to limitations in the K8s libraries")
	}

	if o.pfQuerier == nil {
		return nil, fmt.Errorf("no port forward has been set up")
	}
	resp, err := o.pfQuerier.queryPost(ctx, path, params, nil, body)
	if err != nil {
		return nil, fmt.Errorf("failed to port forward query: %w", err)
	}
	return resp, nil
}
