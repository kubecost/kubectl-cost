package query

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
)

const SavingsRequestSizingPath = "/model/savings/requestSizingV2"

type SavingsParameters struct {
	Ctx context.Context

	QueryParams map[string]string

	QueryBackendOptions
}

type RequestSizingRecommendation struct {
	ClusterID      string `json:"clusterID"`
	Namespace      string `json:"namespace"`
	ControllerKind string `json:"controllerKind"`
	ControllerName string `json:"controllerName"`
	ContainerName  string `json:"containerName"`

	RecommendedRequest struct {
		CPU    string `json:"cpu"`
		Memory string `json:"memory"`
	} `json:"recommendedRequest"`

	MonthlySavings struct {
		CPU    float64 `json:"cpu"`
		Memory float64 `json:"memory"`
	} `json:"monthlySavings"`

	LatestKnownRequest struct {
		CPU    string `json:"cpu"`
		Memory string `json:"memory"`
	} `json:"latestKnownRequest"`

	CurrentEfficiency struct {
		CPU    float64 `json:"cpu"`
		Memory float64 `json:"memory"`
		Total  float64 `json:"total"`
	} `json:"currentEfficiency"`
}

// QuerySavings queries the Kubecost savings/requestSizingV2 API.
func QuerySavings(p SavingsParameters) ([]RequestSizingRecommendation, error) {
	body, err := p.get(p.Ctx, SavingsRequestSizingPath, p.QueryParams)
	if err != nil {
		return nil, err
	}

	recs, err := parseSavings(body)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal savings response: %w", err)
	}

	return recs, nil
}

// parseSavings accepts both a bare list of recommendations and an object that
// holds the list in "Recommendations". An empty or null list is a valid result.
func parseSavings(body []byte) ([]RequestSizingRecommendation, error) {
	if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 && trimmed[0] == '{' {
		var wrapper struct {
			Recommendations json.RawMessage
		}
		if err := json.Unmarshal(trimmed, &wrapper); err != nil {
			return nil, err
		}
		if wrapper.Recommendations == nil {
			return nil, fmt.Errorf("response has no recommendations: %s", trimmed)
		}
		body = wrapper.Recommendations
	}

	var recs []RequestSizingRecommendation
	if err := json.Unmarshal(body, &recs); err != nil {
		return nil, err
	}

	return recs, nil
}
