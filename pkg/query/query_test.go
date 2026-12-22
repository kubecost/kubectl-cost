package query

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// backend returns options whose "port forward" points at a test server that
// answers the given paths with the given bodies, and anything else with a 404.
func backend(t *testing.T, routes map[string]string) QueryBackendOptions {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return QueryBackendOptions{
		AllocationPath:      kubecostAllocationPath,
		PredictSpecCostPath: kubecostPredictPath,
		pfQuerier:           &PortForwardQuerier{baseQueryURL: srv.URL},
	}
}

func TestQueryAllocation(t *testing.T) {
	for _, file := range []string{"v2-allocation.json", "v3-allocation.json"} {
		t.Run(file, func(t *testing.T) {
			body := fixture(t, file)
			opts := backend(t, map[string]string{"/model/allocation": body})
			data, err := QueryAllocation(AllocationParameters{Ctx: context.Background(), QueryBackendOptions: opts})
			if err != nil {
				t.Fatal(err)
			}

			var raw struct {
				Data []map[string]struct {
					TotalCost float64 `json:"totalCost"`
				} `json:"data"`
			}
			mustUnmarshal(t, body, &raw)
			if len(data[0]) != len(raw.Data[0]) || len(data[0]) == 0 {
				t.Fatalf("got %d allocations, want %d", len(data[0]), len(raw.Data[0]))
			}
			for name, alloc := range data[0] {
				want := raw.Data[0][name].TotalCost
				// Each component of the response is rounded separately.
				if got := alloc.TotalCost(); math.Abs(got-want) > 1e-4 {
					t.Errorf("%s: TotalCost() = %v, want %v", name, got, want)
				}
				if alloc.Name != name || alloc.Minutes() <= 0 {
					t.Errorf("%s: decoded name %q, minutes %v", name, alloc.Name, alloc.Minutes())
				}
			}
		})
	}
}

func TestQueryAssets(t *testing.T) {
	for _, file := range []string{"v2-assets.json", "v3-assets.json"} {
		t.Run(file, func(t *testing.T) {
			opts := backend(t, map[string]string{"/model/assets": fixture(t, file)})
			data, err := QueryAssets(AssetParameters{Ctx: context.Background(), QueryBackendOptions: opts})
			if err != nil {
				t.Fatal(err)
			}
			for key, node := range data[0] {
				if node.Properties.Cluster != "cluster-one" || node.Properties.Name != "node-a" {
					t.Errorf("%s: properties = %+v", key, node.Properties)
				}
				if node.TotalCost <= 0 || node.CPUCost <= 0 || node.RAMCost <= 0 || node.Minutes <= 0 {
					t.Errorf("%s: costs not decoded: %+v", key, node)
				}
			}
		})
	}
}

func TestEmptyReplies(t *testing.T) {
	for _, body := range []string{`{"code":200,"data":[null]}`, `{"code":200,"data":[{}]}`, `{"code":200,"data":[]}`, `{"code":200}`} {
		t.Run(body, func(t *testing.T) {
			opts := backend(t, map[string]string{"/model/allocation": body, "/model/assets": body})
			_, err := QueryAllocation(AllocationParameters{Ctx: context.Background(), QueryBackendOptions: opts})
			if !errors.Is(err, ErrNoData) {
				t.Errorf("QueryAllocation error = %v, want ErrNoData", err)
			}
			_, err = QueryAssets(AssetParameters{Ctx: context.Background(), QueryBackendOptions: opts})
			if !errors.Is(err, ErrNoData) {
				t.Errorf("QueryAssets error = %v, want ErrNoData", err)
			}
		})
	}
}

func TestQuerySavings(t *testing.T) {
	var wrapped struct {
		Recommendations []any
	}
	mustUnmarshal(t, fixture(t, "v3-savings.json"), &wrapped)

	tests := []struct {
		name    string
		body    string
		want    int
		wantErr bool
	}{
		{name: "v2 object", body: fixture(t, "v2-savings.json"), want: 3},
		{name: "v3 object", body: fixture(t, "v3-savings.json"), want: 3},
		{name: "bare list", body: mustMarshal(t, wrapped.Recommendations), want: 3},
		{name: "empty list", body: `[]`},
		{name: "null", body: `null`},
		{name: "empty recommendations", body: `{"Count":0,"Recommendations":[]}`},
		{name: "null recommendations", body: `{"Count":0,"Recommendations":null}`},
		{name: "error body", body: `{"code":500,"message":"boom"}`, wantErr: true},
		{name: "not JSON", body: `<html>`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := backend(t, map[string]string{SavingsRequestSizingPath: tt.body})
			recs, err := QuerySavings(SavingsParameters{Ctx: context.Background(), QueryBackendOptions: opts})
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if len(recs) != tt.want {
				t.Fatalf("got %d recommendations, want %d", len(recs), tt.want)
			}
			if tt.want > 0 && recs[0].ControllerName != "workload-a" {
				t.Errorf("controller name = %q", recs[0].ControllerName)
			}
		})
	}
}

func TestClusterIDAndCurrency(t *testing.T) {
	v2 := map[string]string{
		"/model/clusterInfo":    fixture(t, "v2-clusterInfo.json"),
		"/model/getConfigs":     fixture(t, "v2-getConfigs.json"),
		"/model/productConfigs": fixture(t, "v2-productConfigs.json"),
	}
	v3 := map[string]string{"/model/productConfigs": fixture(t, "v3-productConfigs.json")}

	tests := []struct {
		name         string
		routes       map[string]string
		useV2        bool
		openCost     bool
		wantID       string
		wantIDErr    []string
		wantCurrency string
		currencyErr  bool
	}{
		{name: "v3", routes: v3, wantID: "cluster-one", wantCurrency: "USD"},
		{name: "v2", routes: v2, useV2: true, wantID: "cluster-one", wantCurrency: "USD"},
		{name: "opencost", routes: v2, openCost: true, wantID: "cluster-one", wantCurrency: "USD"},
		{name: "v3 other currency", routes: map[string]string{"/model/productConfigs": `{"clusterId":"c","currencyCode":"EUR"}`}, wantID: "c", wantCurrency: "EUR"},
		{name: "v2 other currency", useV2: true, routes: map[string]string{"/model/clusterInfo": `{"data":{"id":"c"}}`, "/model/getConfigs": `{"data":{"currencyCode":"EUR"}}`}, wantID: "c", wantCurrency: "EUR"},
		{name: "v2 server without --use-v2", routes: v2, wantIDErr: []string{"--cluster-id", "--use-v2"}, wantCurrency: "USD"},
		{name: "v2 server without --use-v2, other currency", routes: map[string]string{"/model/productConfigs": `{}`, "/model/getConfigs": `{"data":{"currencyCode":"EUR"}}`}, wantIDErr: []string{"--use-v2"}, wantCurrency: "EUR"},
		{name: "v3 unreachable", routes: nil, wantIDErr: []string{"--cluster-id"}, currencyErr: true},
		{name: "v2 empty ID", useV2: true, routes: map[string]string{"/model/clusterInfo": `{"data":{}}`, "/model/getConfigs": `{}`}, wantIDErr: []string{"--cluster-id"}, wantCurrency: "USD"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := backend(t, tt.routes)
			opts.UseV2, opts.OpenCost = tt.useV2, tt.openCost

			id, err := QueryClusterID(ClusterInfoParameters{Ctx: context.Background(), QueryBackendOptions: opts})
			if id != tt.wantID || (err != nil) != (tt.wantIDErr != nil) {
				t.Errorf("QueryClusterID = %q, %v; want %q", id, err, tt.wantID)
			}
			for _, s := range tt.wantIDErr {
				if err != nil && !strings.Contains(err.Error(), s) {
					t.Errorf("error %q does not mention %q", err, s)
				}
			}

			currency, err := QueryCurrencyCode(CurrencyCodeParameters{Ctx: context.Background(), QueryBackendOptions: opts})
			if currency != tt.wantCurrency || (err != nil) != tt.currencyErr {
				t.Errorf("QueryCurrencyCode = %q, %v; want %q", currency, err, tt.wantCurrency)
			}
		})
	}
}

func TestQuerySpecCost(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		useProxy   bool
		wantNoData bool
		wantErr    string
	}{
		{name: "success", status: 200, body: `[{"namespace":"namespace-a"}]`},
		{name: "no data", status: 500, body: "Failed to predict cost impact of specs: AllocationSet is empty", wantNoData: true, wantErr: "AllocationSet is empty"},
		{name: "other failure", status: 500, body: "boom", wantErr: "boom"},
		{name: "proxy", useProxy: true, status: 200, wantErr: "does not yet support using proxy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				spec, _ := io.ReadAll(r.Body)
				if r.Method != http.MethodPost || r.URL.Path != kubecostPredictPath || string(spec) != "spec" || r.URL.Query().Get("clusterID") != "c" {
					t.Errorf("unexpected request %s %s %q", r.Method, r.URL, spec)
				}
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			}))
			defer srv.Close()

			rows, err := QuerySpecCost(SpecCostParameters{
				Ctx:         context.Background(),
				SpecBytes:   []byte("spec"),
				QueryParams: map[string]string{"clusterID": "c"},
				QueryBackendOptions: QueryBackendOptions{
					UseProxy:            tt.useProxy,
					PredictSpecCostPath: kubecostPredictPath,
					pfQuerier:           &PortForwardQuerier{baseQueryURL: srv.URL},
				},
			})
			if errors.Is(err, ErrNoData) != tt.wantNoData {
				t.Errorf("errors.Is(%v, ErrNoData) = %v", err, !tt.wantNoData)
			}
			if tt.wantErr == "" {
				if err != nil || len(rows) != 1 {
					t.Fatalf("rows = %v, err = %v", rows, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateWindow(t *testing.T) {
	tests := []struct {
		window string
		valid  bool
	}{
		{"1d", true}, {"24h", true}, {"30m", true}, {"2w", true}, {"7d offset 48h", true},
		{"today", true}, {"yesterday", true}, {"week", true}, {"lastweek", true}, {"month", true}, {"lastmonth", true},
		{"1767225600,1767312000", true},
		{"2026-01-01T00:00:00Z,2026-01-02T00:00:00Z", true},
		{"", false}, {"d", false}, {"1y", false}, {"tomorrow", false}, {"7d offset", false},
		{"2026-01-01,2026-01-02", false}, {"2026-01-01T00:00:00Z", false},
	}
	for _, tt := range tests {
		if err := ValidateWindow(tt.window); (err == nil) != tt.valid {
			t.Errorf("ValidateWindow(%q) = %v, want valid=%v", tt.window, err, tt.valid)
		}
	}
}
