package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"k8s.io/client-go/rest"

	"github.com/kubecost/kubectl-cost/pkg/query"
)

// CostOptions holds common options for querying and displaying
// data from the kubecost API
type CostOptions struct {
	window          string
	filterNamespace string
	includeIdle     bool

	isHistorical bool

	query.QueryBackendOptions
}

func addCostOptionsFlags(cmd *cobra.Command, options *CostOptions) {
	cmd.Flags().StringVar(&options.window, "window", "1d", "The window of data to query. See https://github.com/kubecost/docs/blob/master/allocation.md#querying for a detailed explanation of what can be passed here.")
	cmd.Flags().BoolVar(&options.isHistorical, "historical", false, "show the total cost during the window instead of the projected monthly rate based on the data in the window")
	cmd.Flags().BoolVar(&options.includeIdle, "idle", true, "include the __idle__ cost row in the response")

	query.AddQueryBackendOptionsFlags(cmd, &options.QueryBackendOptions)
}

func (co *CostOptions) Complete(restConfig *rest.Config) error {
	if err := co.QueryBackendOptions.Complete(restConfig); err != nil {
		return fmt.Errorf("complete backend opts: %s", err)
	}
	return nil
}

// validateWindow checks the window client-side. Commands call it before
// Complete, which opens a port-forward, so that a typo fails at once.
func (co *CostOptions) validateWindow() error {
	if err := query.ValidateWindow(co.window); err != nil {
		return fmt.Errorf("failed to parse window: %w", err)
	}
	return nil
}

func (co *CostOptions) Validate() error {
	if err := co.validateWindow(); err != nil {
		return err
	}

	if err := co.QueryBackendOptions.Validate(); err != nil {
		return fmt.Errorf("validating query options: %s", err)
	}

	return nil
}

// noDataMessage explains an empty response. namespace is the namespace filter,
// or empty if there was none.
func noDataMessage(window, namespace string) string {
	scope := ""
	if namespace != "" {
		scope = fmt.Sprintf(" in namespace '%s'", namespace)
	}
	return fmt.Sprintf("no cost data found for window '%s'%s; new Kubecost installs can take about 25 minutes to collect data, or try a different --window", window, scope)
}

// queryError wraps an error from an Allocation or Assets query.
func queryError(api, window, namespace string, err error) error {
	if errors.Is(err, query.ErrNoData) {
		return fmt.Errorf("%s: %w", noDataMessage(window, namespace), err)
	}
	return fmt.Errorf("failed to query %s API: %w", api, err)
}

// silenceUsageOnNoData stops cobra from burying a "no data" message under the
// usage text, since the command was invoked correctly.
func silenceUsageOnNoData(c *cobra.Command, err error) error {
	if errors.Is(err, query.ErrNoData) {
		c.SilenceUsage = true
	}
	return err
}
