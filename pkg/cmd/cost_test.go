package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rivo/tview"
	"k8s.io/cli-runtime/pkg/genericclioptions"

	"github.com/kubecost/kubectl-cost/pkg/query"
)

func TestParseLogLevel(t *testing.T) {
	tests := []struct {
		in    string
		level slog.Level
		ok    bool
	}{
		{"trace", slog.LevelDebug - 4, true},
		{"debug", slog.LevelDebug, true},
		{"info", slog.LevelInfo, true},
		{"warn", slog.LevelWarn, true},
		{"error", slog.LevelError, true},
		{"ERROR", slog.LevelError, true},
		{"loud", slog.LevelInfo, false},
		{"", slog.LevelInfo, false},
	}
	for _, tt := range tests {
		level, ok := parseLogLevel(tt.in)
		if level != tt.level || ok != tt.ok {
			t.Errorf("parseLogLevel(%q) = %v, %v; want %v, %v", tt.in, level, ok, tt.level, tt.ok)
		}
	}
}

func TestInitLogging(t *testing.T) {
	defer slog.SetDefault(slog.Default())

	var b bytes.Buffer
	initLogging(&b, "loud")
	slog.Debug("hidden")
	if out := b.String(); !strings.Contains(out, "unknown log level") || strings.Contains(out, "hidden") {
		t.Errorf("unexpected log output: %s", out)
	}
}

// runCost runs the command against a fake API server, which answers every
// request with an empty data set. It returns the combined output, the number of
// requests made and the command's error.
func runCost(t *testing.T, args ...string) (string, int32, error) {
	t.Helper()
	return runCostWithResponse(t, `{"code":200,"data":[{}]}`, args...)
}

// runCostWithResponse is runCost with the given body as the answer to every
// request.
func runCostWithResponse(t *testing.T, body string, args ...string) (string, int32, error) {
	t.Helper()
	defer slog.SetDefault(slog.Default())

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)

	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	config := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters: [{name: fake, cluster: {server: %q}}]
users: [{name: fake, user: {}}]
contexts: [{name: fake, context: {cluster: fake, user: fake}}]
current-context: fake
`, server.URL)
	if err := os.WriteFile(kubeconfig, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	c := NewCmdCost(genericclioptions.IOStreams{In: strings.NewReader(""), Out: &out, ErrOut: &out})
	c.SetOut(&out)
	c.SetErr(&out)
	c.SetArgs(append(args, "--kubeconfig", kubeconfig, "--use-proxy", "--service-name", "fake"))
	err := c.Execute()
	return out.String(), requests.Load(), err
}

func TestWindowRejectedBeforeClusterAccess(t *testing.T) {
	for _, args := range [][]string{
		{"namespace"}, {"deployment"}, {"controller"}, {"pod"}, {"node"}, {"label", "-l", "app"},
	} {
		t.Run(args[0], func(t *testing.T) {
			_, requests, err := runCost(t, append(args, "--window", "1dd")...)
			if err == nil || !strings.Contains(err.Error(), "failed to parse window") {
				t.Fatalf("expected a window error, got %v", err)
			}
			if requests != 0 {
				t.Errorf("made %d requests before rejecting the window", requests)
			}
		})
	}
}

func TestNoDataMessages(t *testing.T) {
	const hint = "new Kubecost installs can take about 25 minutes to collect data, or try a different --window"
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"namespace"}, "no cost data found for window '1d'; " + hint},
		{[]string{"deployment", "-n", "web"}, "no cost data found for window '1d' in namespace 'web'; " + hint},
		{[]string{"controller", "--window", "7d"}, "no cost data found for window '7d'; " + hint},
		{[]string{"pod"}, "no cost data found for window '1d'; " + hint},
		{[]string{"label", "-l", "app"}, "no cost data found for window '1d'; " + hint},
		{[]string{"node"}, "no cost data found for window '1d'; " + hint},
	}
	for _, tt := range tests {
		t.Run(tt.args[0], func(t *testing.T) {
			out, _, err := runCost(t, tt.args...)
			if !errors.Is(err, query.ErrNoData) {
				t.Fatalf("expected ErrNoData, got %v", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q lacks %q", err, tt.want)
			}
			if strings.Contains(out, "Usage:") {
				t.Errorf("usage printed for missing data:\n%s", out)
			}
		})
	}
}

func TestPredictQueryError(t *testing.T) {
	err := predictQueryError("7d offset 48h", fmt.Errorf("wrapped: %w", query.ErrNoData))
	if !errors.Is(err, query.ErrNoData) || !strings.Contains(err.Error(), "--window-cost 1d") {
		t.Errorf("unexpected no data error: %v", err)
	}

	cause := io.ErrUnexpectedEOF
	err = predictQueryError("1d", cause)
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), "speccost") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestTUIViewApply(t *testing.T) {
	view := &tuiView{table: tview.NewTable()}
	agg := []string{"cluster", "namespace"}
	ok := queryResult{aggregation: agg, window: "1d", allocations: []map[string]query.Allocation{
		{"c1/ns1": {Name: "c1/ns1"}},
	}}

	view.apply(ok)
	if rows := view.table.GetRowCount(); rows != 3 {
		t.Fatalf("got %d rows, want header, one row and footer", rows)
	}

	// Other failures keep the data on screen.
	view.apply(queryResult{aggregation: agg, window: "7d", err: io.ErrUnexpectedEOF})
	if view.table.GetRowCount() != 3 || !strings.Contains(view.table.GetTitle(), "Query failed") {
		t.Errorf("rows %d, title %q", view.table.GetRowCount(), view.table.GetTitle())
	}

	for _, empty := range []queryResult{
		{aggregation: agg, window: "7d", err: query.ErrNoData},
		{aggregation: agg, window: "7d"},
	} {
		view.apply(ok)
		view.apply(empty)
		// Toggling a display option redraws; the message must survive.
		view.redraw()
		if view.table.GetRowCount() != 0 || !strings.Contains(view.table.GetTitle(), "no cost data found for window '7d'") {
			t.Errorf("rows %d, title %q", view.table.GetRowCount(), view.table.GetTitle())
		}
	}
}

func TestShowAllResources(t *testing.T) {
	const allocation = `{"code":200,"data":[{"c1/web":{"name":"c1/web","start":"2026-01-01T00:00:00Z","end":"2026-01-02T00:00:00Z","cpuCost":1}}]}`
	const asset = `{"code":200,"data":[{"a":{"type":"Node","properties":{"cluster":"c1","name":"n1"},"nodeType":"m5.large","minutes":1440,"cpuCost":1,"ramCost":2,"totalCost":3}}]}`
	allocationCols := []string{"CPU", "MEMORY", "GPU", "PV", "NETWORK", "SHARED COST", "LOAD BALANCER COST"}
	assetCols := []string{"ASSET TYPE", "CPU COST", "RAM COST"}

	tests := []struct {
		args []string
		body string
		cols []string
	}{
		{[]string{"namespace"}, allocation, allocationCols},
		{[]string{"deployment"}, allocation, allocationCols},
		{[]string{"controller"}, allocation, allocationCols},
		{[]string{"pod"}, allocation, allocationCols},
		{[]string{"label", "-l", "app"}, allocation, allocationCols},
		{[]string{"node"}, asset, assetCols},
	}
	for _, tt := range tests {
		t.Run(tt.args[0], func(t *testing.T) {
			for _, flag := range []string{"", "-A", "--show-all-resources"} {
				args := slices.Clone(tt.args)
				if flag != "" {
					args = append(args, flag)
				}
				out, _, err := runCostWithResponse(t, tt.body, args...)
				if err != nil {
					t.Fatal(err)
				}
				for _, col := range tt.cols {
					if got, want := strings.Contains(out, "| "+col+" "), flag != ""; got != want {
						t.Errorf("flag %q: column %q shown = %v, want %v:\n%s", flag, col, got, want, out)
					}
				}
			}
		})
	}

	t.Run("efficiency can be hidden", func(t *testing.T) {
		out, _, err := runCostWithResponse(t, allocation, "namespace", "-A", "--show-efficiency=false")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "EFF") {
			t.Errorf("efficiency shown despite --show-efficiency=false:\n%s", out)
		}
	})
}
