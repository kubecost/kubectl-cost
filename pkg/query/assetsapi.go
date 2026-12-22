package query

import (
	"context"
	"encoding/json"
	"fmt"
)

type assetResponse struct {
	Code int                    `json:"code"`
	Data []map[string]AssetNode `json:"data"`
}

type AssetParameters struct {
	Ctx context.Context

	Window             string
	Aggregate          string
	DisableAdjustments bool
	Accumulate         string
	FilterTypes        string

	QueryBackendOptions
}

// QueryAssets queries /model/assets by proxying a request to Kubecost
// through the Kubernetes API server if useProxy is true or, if it isn't, by
// temporarily port forwarding to a Kubecost pod. On success the first element
// of the result is non-empty; otherwise ErrNoData is returned.
func QueryAssets(p AssetParameters) ([]map[string]AssetNode, error) {

	// aggregate, accumulate, and disableAdjustments are hardcoded;
	// as other asset types are added in to be filtered by, this may change,
	// but for now anything beyond isn't needed.

	requestParams := map[string]string{
		"window":      p.Window,
		"accumulate":  p.Accumulate,
		"filterTypes": p.FilterTypes,
	}

	if p.Aggregate != "" {
		requestParams["aggregate"] = p.Aggregate
	}

	body, err := p.get(p.Ctx, "/model/assets", requestParams)
	if err != nil {
		return nil, err
	}

	var ar assetResponse
	if err := json.Unmarshal(body, &ar); err != nil {
		return nil, fmt.Errorf("failed to unmarshal assets response: %w", err)
	}
	if len(ar.Data) == 0 || len(ar.Data[0]) == 0 {
		return nil, ErrNoData
	}

	return ar.Data, nil
}
