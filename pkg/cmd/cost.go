package cmd

import (
	"fmt"
	"io"
	"log/slog"
	"strings"

	"k8s.io/cli-runtime/pkg/genericclioptions"
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"github.com/spf13/cobra"
)

// Note that the auth/gcp import is necessary https://github.com/kubernetes/client-go/issues/242
// Similar may be required for AWS

var (
	costExample = `
    # Show the projected monthly rate for each namespace
    # based on the last 5 days of activity.
    %[1]s cost namespace --window 5d

    # Predict the cost of the Deployment defined in k8s-deployment.yaml.
    %[1]s cost predict -f 'k8s-deployment.yaml' \
      --show-cost-per-resource-hr

    # Show how much each namespace cost over the past 5 days
    # with additional CPU and memory cost and without efficiency.
    %[1]s cost namespace \
      --historical \
      --window 5d \
      --show-cpu \
      --show-memory \
      --show-efficiency=false

    # Show the projected monthly rate for each controller
    # based on the last 5 days of activity with PV (persistent
    # volume) cost breakdown.
    %[1]s cost controller --window 5d --show-pv

    # Show costs over the past 5 days broken down by the value
    # of the "app" label:
    %[1]s cost label --historical -l app

    # Show the projected monthly rate for each deployment
    # based on the last month of activity with CPU, memory,
    # GPU, PV, network, shared, and load balancer cost breakdown.
    %[1]s cost deployment --window month -A

    # Show the projected monthly rate for each deployment
    # in the "kubecost" namespace based on the last 3 days
    # of activity with CPU cost breakdown.
    %[1]s cost deployment \
      --window 3d \
      --show-cpu \
      -n kubecost

    # The same, but with a non-standard Kubecost deployment
    # in the namespace "kubecost-staging" with the frontend
    # service called "kubecost-staging-frontend".
    %[1]s cost deployment \
      --window 3d \
      --show-cpu \
      -n kubecost \
      -N kubecost-staging \
      --service-name kubecost-staging-frontend

    # Show how much each pod in the "kube-system" namespace
    # cost yesterday, including CPU-specific cost.
    %[1]s cost pod \
      --historical \
      --window yesterday \
      --show-cpu \
      -n kube-system

    # Query a Kubecost 2.x install instead of 3.x.
    %[1]s cost namespace --use-v2
`

	errNoContext = fmt.Errorf("no context is currently set, use %q to select a new one", "kubectl config use-context <context>")
)

// NewCmdCost provides a cobra command that acts as a parent command
// for all subcommands. It provides only basic usage information. See
// common.go and the subcommands for the actual functionality.
func NewCmdCost(streams genericclioptions.IOStreams) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cost",
		Short: "View cluster cost information.",
		Long: `
kubectl-cost is a CLI frontend for Kubecost, a highly accurate provider of
Kubernetes cluster cost information and optimization opportunities.

kubectl-cost requires Kubecost to be installed in your Kubernetes cluster. Make
sure to check out the examples and full set of flags (--help) if you have a
non-default Kubecost install, like running in a custom namespace!

kubectl-cost works with Kubecost 3.x by default. Use --use-v2 to query a
Kubecost 2.x install.

If you don't have Kubecost installed yet, all it takes is Helm and two minutes:

helm repo add kubecost https://kubecost.github.io/kubecost/
helm repo update
helm install kubecost kubecost/kubecost \
    --namespace kubecost \
    --create-namespace \
    --set global.clusterId=<your-cluster-name>
`,
		Example:      fmt.Sprintf(costExample, "kubectl"),
		SilenceUsage: true,
		RunE: func(c *cobra.Command, args []string) error {
			return fmt.Errorf("please use a subcommand")
		},
	}

	cmd.PersistentFlags().String("log-level", "info", "Set the log level from one of: 'trace', 'debug', 'info', 'warn', 'error'.")

	cmd.PersistentPreRunE = func(c *cobra.Command, args []string) error {
		level, err := c.Flags().GetString("log-level")
		if err != nil {
			return fmt.Errorf("reading --log-level: %w", err)
		}
		initLogging(streams.ErrOut, level)
		return nil
	}

	// Show usage on error because this command is just a base
	// for the subcommands
	cmd.SilenceUsage = false

	// TODO: disable cluster in single-cluster case
	cmd.AddCommand(buildStandardAggregatedAllocationCommand(streams,
		"namespace",
		[]string{"ns"},
		[]string{"cluster", "namespace"},
		false,
	))
	cmd.AddCommand(buildStandardAggregatedAllocationCommand(streams,
		"deployment",
		[]string{"deploy"},
		[]string{"cluster", "namespace", "deployment"},
		true,
	))
	cmd.AddCommand(buildStandardAggregatedAllocationCommand(streams,
		"controller",
		nil,
		[]string{"cluster", "namespace", "controller"},
		true,
	))
	cmd.AddCommand(buildStandardAggregatedAllocationCommand(streams,
		"pod",
		[]string{"po"},
		[]string{"cluster", "namespace", "pod"},
		true,
	))
	cmd.AddCommand(newCmdCostLabel(streams))
	cmd.AddCommand(newCmdCostNode(streams))
	cmd.AddCommand(newCmdTUI(streams))
	cmd.AddCommand(newCmdVersion(streams))
	cmd.AddCommand(NewCmdPredict(streams))
	cmd.AddCommand(newCmdCostSavings(streams))

	return cmd
}

// levelTrace is below slog's lowest named level.
const levelTrace = slog.LevelDebug - 4

// parseLogLevel converts a --log-level value. ok is false for an unknown value,
// in which case the level is info.
func parseLogLevel(s string) (level slog.Level, ok bool) {
	switch strings.ToLower(s) {
	case "trace":
		return levelTrace, true
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	}
	return slog.LevelInfo, false
}

// initLogging points the default slog logger at w.
func initLogging(w io.Writer, levelName string) {
	level, ok := parseLogLevel(levelName)
	slog.SetDefault(slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})))
	if !ok {
		slog.Warn("unknown log level, using info", "log-level", levelName)
	}
}
