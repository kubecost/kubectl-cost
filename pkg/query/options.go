package query

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/kubecost/kubectl-cost/pkg/cmd/utilities"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// OpenCost specification parameter values
const (
	OpenCostServiceName      = "opencost"
	OpenCostServiceNamespace = "opencost"
	OpenCostServicePort      = 9003
	OpenCostAllocationPath   = "/allocation/compute"
)

// Kubecost default parameter values
const (
	kubecostServicePort     = 9090
	kubecostAllocationPath  = "/model/allocation"
	kubecostPredictPath     = "/model/prediction/speccost"
	kubecostV3ServiceSuffix = "-frontend"
	kubecostV2ServiceSuffix = "-cost-analyzer"
)

// QueryBackendOptions holds common options for managing the query backend used
// by kubectl-cost, like service name, namespace, etc.
type QueryBackendOptions struct {
	// If set, will proxy a request through the K8s API server
	// instead of port forwarding.
	UseProxy bool

	// If set, query a Kubecost v2 (or earlier) installation instead of
	// Kubecost v3.
	UseV2 bool

	// HelmReleaseName is used to template into service name/etc. to require
	// less flags if Kubecost is installed in a non-"kubecost" namespace.
	//
	// Defaults to "kubecost".
	HelmReleaseName string

	// The name of the K8s service for Kubecost. By default, this is templated
	// from HelmReleaseName.
	ServiceName string

	// The namespace in which Kubecost is running. By default, this is templated
	// from HelmReleaseName.
	KubecostNamespace string

	// The port at which the Service should be queried
	ServicePort int

	// A path which can serve Allocation queries, e.g. "/model/allocation"
	AllocationPath string

	// A path which can serve Spec Cost Prediction queries.
	// e.g. "/prediction/speccost"
	PredictSpecCostPath string

	// A boolean value  to automatically set parameters according to OpenCost specification.
	OpenCost bool

	// flags is used to tell explicitly passed flags apart from defaults. It is
	// nil if the options were not set up through AddQueryBackendOptionsFlags.
	flags *pflag.FlagSet
	// envErr is an invalid environment variable, reported by Complete.
	envErr error

	restConfig *rest.Config
	pfQuerier  *PortForwardQuerier
}

// explicit reports whether the user set an option, as opposed to it holding a
// default. Without a FlagSet, any non-zero value counts as set.
func (o *QueryBackendOptions) explicit(flag string, nonZero bool) bool {
	if o.flags == nil {
		return nonZero
	}
	return o.flags.Changed(flag) && nonZero
}

// applyDefaults fills in everything the user did not explicitly set, according
// to the selected backend. It does not access the cluster.
func (o *QueryBackendOptions) applyDefaults() error {
	if o.OpenCost && o.UseV2 {
		if o.flags != nil && o.flags.Changed("use-v2") {
			return fmt.Errorf("--use-v2 and --opencost cannot be used together")
		}
		// Only the environment variable asked for v2; --opencost wins.
		o.UseV2 = false
	}

	serviceName := o.HelmReleaseName + kubecostV3ServiceSuffix
	if o.UseV2 {
		serviceName = o.HelmReleaseName + kubecostV2ServiceSuffix
	}
	namespace := o.HelmReleaseName
	port := kubecostServicePort
	allocationPath := kubecostAllocationPath
	if o.OpenCost {
		serviceName = OpenCostServiceName
		namespace = OpenCostServiceNamespace
		port = OpenCostServicePort
		allocationPath = OpenCostAllocationPath
	}

	if !o.explicit("service-name", o.ServiceName != "") {
		o.ServiceName = serviceName
	}
	if !o.explicit("kubecost-namespace", o.KubecostNamespace != "") {
		o.KubecostNamespace = namespace
	}
	if !o.explicit("service-port", o.ServicePort != 0) {
		o.ServicePort = port
	}
	if !o.explicit("allocation-path", o.AllocationPath != "") {
		o.AllocationPath = allocationPath
	}
	if o.PredictSpecCostPath == "" {
		o.PredictSpecCostPath = kubecostPredictPath
	}

	return nil
}

// checkBackendService verifies that the default service of the selected
// Kubecost version exists, and points the user at the other version if that is
// what is installed. Errors other than NotFound are ignored: a user may be
// allowed to proxy to a service without being allowed to get it.
func checkBackendService(ctx context.Context, clientset kubernetes.Interface, namespace, release string, useV2 bool) error {
	wanted, other := release+kubecostV3ServiceSuffix, release+kubecostV2ServiceSuffix
	if useV2 {
		wanted, other = other, wanted
	}
	services := clientset.CoreV1().Services(namespace)

	_, err := services.Get(ctx, wanted, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		slog.Debug("unable to check for the Kubecost service, continuing", "service", wanted, "namespace", namespace, "error", err)
		return nil
	}

	_, otherErr := services.Get(ctx, other, metav1.GetOptions{})
	switch {
	case otherErr == nil && useV2:
		return fmt.Errorf("found Kubecost v3 (service '%s' in namespace '%s'), but Kubecost v2 was requested; re-run without --use-v2 and unset KUBECTL_COST_USE_V2", other, namespace)
	case otherErr == nil:
		return fmt.Errorf("found Kubecost v2 (service '%s' in namespace '%s'), but kubectl cost now defaults to Kubecost v3; re-run with --use-v2 or set KUBECTL_COST_USE_V2=true", other, namespace)
	default:
		return fmt.Errorf("Kubecost service '%s' not found in namespace '%s'; check the --kubecost-namespace, --release-name and --service-name flags: %w", wanted, namespace, err)
	}
}

// Complete applies defaults and prepares access to the backend.
func (o *QueryBackendOptions) Complete(restConfig *rest.Config) error {
	if o.envErr != nil {
		return o.envErr
	}

	serviceNameGiven := o.explicit("service-name", o.ServiceName != "")
	if err := o.applyDefaults(); err != nil {
		return err
	}
	slog.Debug("query backend", "service", o.ServiceName, "namespace", o.KubecostNamespace, "port", o.ServicePort)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	if !serviceNameGiven && !o.OpenCost {
		clientset, err := kubernetes.NewForConfig(restConfig)
		if err != nil {
			return fmt.Errorf("failed to create clientset: %w", err)
		}
		if err := checkBackendService(ctx, clientset, o.KubecostNamespace, o.HelmReleaseName, o.UseV2); err != nil {
			return err
		}
	}

	if o.UseProxy {
		o.restConfig = restConfig
		return nil
	}

	pfQ, err := CreatePortForwardForService(restConfig, o.KubecostNamespace, o.ServiceName, o.ServicePort, ctx)
	if err != nil {
		return fmt.Errorf("port-forwarding requested service '%s' (port %d) in namespace '%s': %w", o.ServiceName, o.ServicePort, o.KubecostNamespace, err)
	}
	o.pfQuerier = pfQ
	return nil
}

func (o *QueryBackendOptions) Validate() error {
	if o.ServiceName == "" {
		return fmt.Errorf("service name cannot be empty")
	}
	if o.KubecostNamespace == "" {
		return fmt.Errorf("namespace for Kubecost cannot be empty")
	}
	return nil
}

func AddQueryBackendOptionsFlags(cmd *cobra.Command, options *QueryBackendOptions) {
	cmd.Flags().StringVarP(&options.HelmReleaseName, "release-name", "r", "kubecost", "The name of the Helm release, used to template service names if they are unset. For example, if Kubecost is installed with 'helm install kubecost2 kubecost/kubecost', then this should be set to 'kubecost2'.")
	cmd.Flags().StringVarP(&options.KubecostNamespace, "kubecost-namespace", "N", "", "The namespace that Kubecost is deployed in. Requests to the API will be directed to this namespace. Defaults to the Helm release name.")

	cmd.Flags().IntVar(&options.ServicePort, "service-port", kubecostServicePort, "The port of the service at which the APIs are running. If using OpenCost, this defaults to 9003.")
	cmd.Flags().StringVar(&options.ServiceName, "service-name", "", "The name of the Kubecost service to query. By default, it is '<release-name>-frontend', or '<release-name>-cost-analyzer' with --use-v2, and should not need to be overridden.")
	cmd.Flags().BoolVar(&options.UseProxy, "use-proxy", false, "Instead of temporarily port-forwarding, proxy a request to Kubecost through the Kubernetes API server.")
	cmd.Flags().BoolVar(&options.UseV2, "use-v2", false, "Use a Kubecost v2 (or earlier) installation instead of Kubecost v3. Can also be set with the environment variable KUBECTL_COST_USE_V2=true.")
	cmd.Flags().StringVar(&options.AllocationPath, "allocation-path", kubecostAllocationPath, "URL path at which Allocation queries can be served from the configured service. If using OpenCost, this defaults to '/allocation/compute'.")
	cmd.Flags().StringVar(&options.PredictSpecCostPath, "predict-speccost-path", kubecostPredictPath, "URL path at which Prediction queries can be served from the configured service.")
	cmd.Flags().BoolVar(&options.OpenCost, "opencost", false, "Set true to configure Kubecost parameters according to the OpenCost default specification. It changes the defaults to '--service-port 9003 --service-name opencost --kubecost-namespace opencost --allocation-path /allocation/compute'.")

	options.flags = cmd.Flags()

	// KUBECTL_COST_USE_PROXY and KUBECTL_COST_USE_V2 set the defaults of
	// their flags.
	options.envErr = nil
	for _, flag := range []string{"use-proxy", "use-v2"} {
		if err := utilities.BindFlagToEnv(cmd, flag); err != nil {
			options.envErr = err
		}
	}
}
