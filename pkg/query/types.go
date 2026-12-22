package query

import "time"

// HoursPerMonth is the average number of hours in a month, as used by the
// Kubecost APIs when projecting monthly rates.
const HoursPerMonth = 730.0

// Allocation holds the fields of a Kubecost/OpenCost Allocation API response
// that kubectl-cost uses. Unknown response fields are ignored.
type Allocation struct {
	Name  string    `json:"name"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`

	CPUCoreRequestAverage float64 `json:"cpuCoreRequestAverage"`
	CPUCoreUsageAverage   float64 `json:"cpuCoreUsageAverage"`
	CPUCost               float64 `json:"cpuCost"`
	CPUCostAdjustment     float64 `json:"cpuCostAdjustment"`

	RAMBytesRequestAverage float64 `json:"ramByteRequestAverage"`
	RAMBytesUsageAverage   float64 `json:"ramByteUsageAverage"`
	RAMCost                float64 `json:"ramCost"`
	RAMCostAdjustment      float64 `json:"ramCostAdjustment"`

	GPUCost           float64 `json:"gpuCost"`
	GPUCostAdjustment float64 `json:"gpuCostAdjustment"`

	NetworkCost           float64 `json:"networkCost"`
	NetworkCostAdjustment float64 `json:"networkCostAdjustment"`

	LoadBalancerCost           float64 `json:"loadBalancerCost"`
	LoadBalancerCostAdjustment float64 `json:"loadBalancerCostAdjustment"`

	PVs              map[string]PVAllocation `json:"pvs"`
	PVCostAdjustment float64                 `json:"pvCostAdjustment"`

	SharedCost   float64 `json:"sharedCost"`
	ExternalCost float64 `json:"externalCost"`
}

// PVAllocation is the share of a persistent volume attributed to an Allocation.
type PVAllocation struct {
	Cost float64 `json:"cost"`
}

// Minutes is the length of time the Allocation was running.
func (a Allocation) Minutes() float64 {
	return a.End.Sub(a.Start).Minutes()
}

// PVCost is the unadjusted cost of all PVs attached to the Allocation.
func (a Allocation) PVCost() float64 {
	cost := 0.0
	for _, pv := range a.PVs {
		cost += pv.Cost
	}
	return cost
}

// TotalCost is the cost of all resources, including adjustments. It is summed
// from the components, not read from the response's rounded totalCost field.
func (a Allocation) TotalCost() float64 {
	return a.cpuTotalCost() +
		a.ramTotalCost() +
		a.GPUCost + a.GPUCostAdjustment +
		a.PVCost() + a.PVCostAdjustment +
		a.NetworkCost + a.NetworkCostAdjustment +
		a.LoadBalancerCost + a.LoadBalancerCostAdjustment +
		a.SharedCost +
		a.ExternalCost
}

// CPUEfficiency is the ratio of CPU usage to request. See efficiency.
func (a Allocation) CPUEfficiency() float64 {
	return efficiency(a.CPUCoreUsageAverage, a.CPUCoreRequestAverage, a.CPUCost)
}

// RAMEfficiency is the ratio of RAM usage to request. See efficiency.
func (a Allocation) RAMEfficiency() float64 {
	return efficiency(a.RAMBytesUsageAverage, a.RAMBytesRequestAverage, a.RAMCost)
}

// TotalEfficiency is the cost-weighted average of CPU and RAM efficiency, or
// zero if there is no CPU or RAM cost.
func (a Allocation) TotalEfficiency() float64 {
	cpu, ram := a.cpuTotalCost(), a.ramTotalCost()
	if cpu+ram <= 0 {
		return 0
	}
	return (a.CPUEfficiency()*cpu + a.RAMEfficiency()*ram) / (cpu + ram)
}

func (a Allocation) cpuTotalCost() float64 { return a.CPUCost + a.CPUCostAdjustment }
func (a Allocation) ramTotalCost() float64 { return a.RAMCost + a.RAMCostAdjustment }

// efficiency is usage divided by request. With no request it is 1 if there is
// both usage and cost, and otherwise 0.
func efficiency(usage, request, cost float64) float64 {
	if request > 0 {
		return usage / request
	}
	if usage == 0 || cost == 0 {
		return 0
	}
	return 1
}

// AssetProperties identifies an asset.
type AssetProperties struct {
	Cluster string `json:"cluster"`
	Name    string `json:"name"`
}

// AssetNode holds the fields of a Node in an Assets API response that
// kubectl-cost uses.
type AssetNode struct {
	Properties AssetProperties `json:"properties"`
	Minutes    float64         `json:"minutes"`
	NodeType   string          `json:"nodeType"`
	CPUCost    float64         `json:"cpuCost"`
	RAMCost    float64         `json:"ramCost"`
	TotalCost  float64         `json:"totalCost"`
}
