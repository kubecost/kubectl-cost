package query

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"k8s.io/client-go/rest"
)

type CostPrediction struct {
	TotalMonthlyRate float64 `json:"totalMonthlyRate"`
	CPUMonthlyRate   float64 `json:"cpuMonthlyRate"`
	RAMMonthlyRate   float64 `json:"ramMonthlyRate"`
	GPUMonthlyRate   float64 `json:"gpuMonthlyRate"`

	MonthlyCPUCoreHours float64 `json:"monthlyCPUCoreHours"`
	MonthlyRAMByteHours float64 `json:"monthlyRAMByteHours"`
	MonthlyGPUHours     float64 `json:"monthlyGPUHours"`
}

type SpecCostDiff struct {
	Namespace      string `json:"namespace"`
	ControllerKind string `json:"controllerKind"`
	ControllerName string `json:"controllerName"`

	CostBefore CostPrediction `json:"costBefore"`
	CostAfter  CostPrediction `json:"costAfter"`
	CostChange CostPrediction `json:"costChange"`
}

type SpecCostParameters struct {
	RestConfig *rest.Config
	Ctx        context.Context

	SpecBytes   []byte
	QueryParams map[string]string

	QueryBackendOptions
}

type SpecCostResponse = []SpecCostDiff

func QuerySpecCost(p SpecCostParameters) (SpecCostResponse, error) {
	body, err := p.post(p.Ctx, p.PredictSpecCostPath, p.QueryParams, p.SpecBytes)
	if err != nil {
		// The server fails with a 500 when it has no usage data to predict with.
		if strings.Contains(err.Error(), "AllocationSet is empty") {
			err = fmt.Errorf("%w: %w", ErrNoData, err)
		}
		return SpecCostResponse{}, err
	}

	slog.Debug("Response raw: " + string(body))

	var resp SpecCostResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return resp, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return resp, nil
}
