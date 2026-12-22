package display

import (
	"strings"
	"testing"
	"time"

	"github.com/kubecost/kubectl-cost/pkg/query"
)

func testAllocation(name string, cpuCost float64, d time.Duration) query.Allocation {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return query.Allocation{Name: name, Start: start, End: start.Add(d), CPUCost: cpuCost}
}

// assertContainsAll checks for substrings, since row order is not significant.
func assertContainsAll(t *testing.T, out string, want []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func TestMakeAllocationTable(t *testing.T) {
	day := 24 * time.Hour
	tests := []struct {
		name        string
		aggregation []string
		allocName   string
		duration    time.Duration
		project     bool
		want        []string
	}{
		{"historical", []string{"cluster", "namespace"}, "c1/ns1", day, false, []string{"c1,ns1,2.000000", "SUMMED,,USD 2.000000"}},
		{"projected", []string{"cluster", "namespace"}, "c1/ns1", day, true, []string{"c1,ns1,60.000000", "SUMMED,,USD 60.000000"}},
		{"zero minutes", []string{"cluster", "namespace"}, "c1/ns1", 0, true, []string{"c1,ns1,0.000000", "SUMMED,,USD 0.000000"}},
		{"idle", []string{"cluster", "namespace"}, "__idle__", day, false, []string{"__idle__,__idle__,2.000000"}},
		{"v3 idle with cluster", []string{"cluster", "namespace"}, "c1/__idle__", day, false, []string{"c1,__idle__,2.000000"}},
		{"v3 unallocated", []string{"cluster", "namespace", "pod"}, "c1/__unallocated__/__unmounted__", day, false, []string{"c1,__unallocated__,__unmounted__,2.000000"}},
		{"missing fields", []string{"cluster", "namespace", "pod"}, "c1", day, false, []string{"c1,,,2.000000"}},
		{"surplus fields", []string{"cluster", "label:app"}, "c1/team/web/api", day, false, []string{"c1,team/web/api,2.000000"}},
		{"empty name", []string{"cluster", "namespace"}, "", day, false, []string{",,2.000000"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			allocs := map[string]query.Allocation{tt.allocName: testAllocation(tt.allocName, 2, tt.duration)}
			opts := AllocationDisplayOptions{}
			out := MakeAllocationTable(tt.aggregation, allocs, opts, "USD", tt.project).RenderCSV()
			assertContainsAll(t, out, tt.want)
			for _, bad := range []string{"Inf", "NaN"} {
				if strings.Contains(out, bad) {
					t.Errorf("output contains %s:\n%s", bad, out)
				}
			}
		})
	}
}

func TestAllocationTableLabelHeader(t *testing.T) {
	out := MakeAllocationTable([]string{"cluster", "label:app"}, nil, AllocationDisplayOptions{}, "USD", true).Render()
	assertContainsAll(t, out, []string{"| CLUSTER ", "| LABEL:APP ", "| MONTHLY RATE (ALL) |"})
}

func TestTitle(t *testing.T) {
	for in, want := range map[string]string{
		"cluster":                      "Cluster",
		"label:app":                    "Label:App",
		"label:app.kubernetes.io/name": "Label:App.Kubernetes.Io/Name",
		"label:pod_template-hash":      "Label:Pod_template-Hash",
		"label:k8s app":                "Label:K8s App",
		"":                             "",
	} {
		if got := title(in); got != want {
			t.Errorf("title(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMakeAssetTable(t *testing.T) {
	tests := []struct {
		name    string
		minutes float64
		project bool
		want    []string
	}{
		{"historical", 1440, false, []string{"c1,n1,m5.large,1.000000,2.000000,3.000000", "SUMMED,,,USD 1.000000,USD 2.000000,USD 3.000000"}},
		{"projected", 1440, true, []string{"c1,n1,m5.large,30.000000,60.000000,90.000000"}},
		{"zero minutes", 0, true, []string{"c1,n1,m5.large,0.000000,0.000000,0.000000"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assets := map[string]query.AssetNode{"a": {
				Properties: query.AssetProperties{Cluster: "c1", Name: "n1"},
				Minutes:    tt.minutes,
				NodeType:   "m5.large",
				CPUCost:    1,
				RAMCost:    2,
				TotalCost:  3,
			}}
			opts := AssetDisplayOptions{ShowCPUCost: true, ShowMemoryCost: true, ShowAssetType: true}
			assertContainsAll(t, MakeAssetTable("Node", assets, opts, "USD", tt.project).RenderCSV(), tt.want)
		})
	}
}
