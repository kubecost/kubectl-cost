package query

import (
	"context"
	"encoding/json"
	"fmt"
)

type AllocationParameters struct {
	Ctx context.Context

	QueryParams map[string]string

	QueryBackendOptions
}

type allocationResponse struct {
	Code int                     `json:"code"`
	Data []map[string]Allocation `json:"data"`
}

// QueryAllocation queries the Allocation API by proxying a request to Kubecost
// through the Kubernetes API server if useProxy is true or, if it isn't, by
// temporarily port forwarding to a Kubecost pod. On success the first element
// of the result is non-empty; otherwise ErrNoData is returned.
func QueryAllocation(p AllocationParameters) ([]map[string]Allocation, error) {
	body, err := p.get(p.Ctx, p.AllocationPath, p.QueryParams)
	if err != nil {
		return nil, err
	}

	var ar allocationResponse
	if err := json.Unmarshal(body, &ar); err != nil {
		return nil, fmt.Errorf("failed to unmarshal allocation response: %w", err)
	}
	if len(ar.Data) == 0 || len(ar.Data[0]) == 0 {
		return nil, ErrNoData
	}

	return ar.Data, nil
}
