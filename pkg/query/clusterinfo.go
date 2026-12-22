package query

import (
	"context"
	"encoding/json"
	"fmt"
)

type clusterinfoResponse struct {
	Data struct {
		ClusterID string `json:"id"`
	} `json:"data"`
}

type ClusterInfoParameters struct {
	Ctx context.Context

	QueryBackendOptions
}

// QueryClusterID returns the ID of the cluster Kubecost considers its own.
func QueryClusterID(p ClusterInfoParameters) (string, error) {
	var clusterID string
	var err error
	hint := "specify it with --cluster-id"

	if p.usesProductConfigs() {
		hint += "; if this is a Kubecost v2 installation, re-run with --use-v2"

		var configs productConfigs
		configs, err = p.productConfigs(p.Ctx)
		clusterID = configs.ClusterID
	} else {
		var body []byte
		body, err = p.get(p.Ctx, "/model/clusterInfo", nil)
		if err == nil {
			var resp clusterinfoResponse
			if err = json.Unmarshal(body, &resp); err != nil {
				err = fmt.Errorf("failed to unmarshal cluster info response: %w", err)
			}
			clusterID = resp.Data.ClusterID
		}
	}

	if err != nil {
		return "", fmt.Errorf("failed to get cluster ID (%s): %w", hint, err)
	}
	if clusterID == "" {
		return "", fmt.Errorf("Kubecost did not report a cluster ID; %s", hint)
	}

	return clusterID, nil
}
