package utilities

import (
	"fmt"
	"os"
	"strings"

	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/rest"

	"github.com/spf13/cobra"
)

const (
	EnvPrefix = "KUBECTL_COST"
)

// KubeOptions provides information required to communicate
// with the Kubernetes API
type KubeOptions struct {
	configFlags *genericclioptions.ConfigFlags

	RestConfig *rest.Config
	args       []string

	// Namespace should be the currently-configured defaultNamespace of the client.
	// This allows e.g. predict to fill in the defaultNamespace if one is not provided
	// in the workload spec.
	DefaultNamespace string

	genericclioptions.IOStreams
}

// NewCommonCostOptions creates the default set of cost options
func NewKubeOptions(streams genericclioptions.IOStreams) *KubeOptions {
	return &KubeOptions{
		configFlags: genericclioptions.NewConfigFlags(true),

		IOStreams: streams,
	}
}

// Complete sets all information required for getting cost information
func (o *KubeOptions) Complete(cmd *cobra.Command, args []string) error {
	o.args = args

	var err error

	o.RestConfig, err = o.configFlags.ToRESTConfig()
	if err != nil {
		return fmt.Errorf("converting to REST config: %s", err)
	}

	o.DefaultNamespace, _, err = o.configFlags.ToRawKubeConfigLoader().Namespace()
	if err != nil {
		return fmt.Errorf("retrieving default namespace: %s", err)
	}

	return nil
}

// Validate ensures that all required arguments and flag values are provided
func (o *KubeOptions) Validate() error {

	return nil
}

// AddKubeOptionsFlags sets up the cobra command with the flags from
// KubeOptions' configFlags so that a kube client can be built to a
// user's specification. Its one modification is to change the name
// of the namespace flag to kubecost-namespace because we want to
// "behave as expected", i.e. --namespace affects the request to the
// kubecost API, not the request to the k8s API.
func AddKubeOptionsFlags(cmd *cobra.Command, ko *KubeOptions) {
	// By setting Namespace to nil, AddFlags won't create
	// the --namespace flag, which we want to use for scoping
	// kubecost requests (for some subcommands). We can then
	// create a differently-named flag for the same variable.
	ko.configFlags.Namespace = nil
	ko.configFlags.AddFlags(cmd.Flags())

	// Reset Namespace to a valid string to avoid a nil pointer
	// deref.
	// emptyStr := ""
	// ko.configFlags.Namespace = &emptyStr
}

// BindFlagToEnv makes the environment variable KUBECTL_COST_<FLAG_NAME> supply
// the default of a flag, giving the precedence command line > environment
// variable > built-in default. It must be called after the flag is defined.
//
// The flag is not marked as Changed, so callers can still tell an explicit
// command line flag apart from an environment variable. An empty variable is
// treated as unset. A value the flag can't parse is returned as an error and
// leaves the flag untouched.
func BindFlagToEnv(cmd *cobra.Command, flag string) error {
	f := cmd.Flags().Lookup(flag)
	if f == nil {
		return fmt.Errorf("binding environment variable: no flag named %q", flag)
	}

	name := EnvPrefix + "_" + strings.ToUpper(strings.ReplaceAll(f.Name, "-", "_"))
	val, ok := os.LookupEnv(name)
	if !ok || val == "" || f.Changed {
		return nil
	}

	// Set the Value directly: FlagSet.Set would mark the flag as Changed.
	previous := f.Value.String()
	if err := f.Value.Set(val); err != nil {
		// Some Values are modified even when parsing fails.
		if restoreErr := f.Value.Set(previous); restoreErr != nil {
			return fmt.Errorf("restoring flag %q: %w", flag, restoreErr)
		}
		return fmt.Errorf("invalid value %q for environment variable %s: %w", val, name, err)
	}
	f.DefValue = f.Value.String()

	return nil
}
