package query

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func mustUnmarshal(t *testing.T, body string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), v); err != nil {
		t.Fatal(err)
	}
}

func mustMarshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDefaultsAndPrecedence(t *testing.T) {
	type want struct {
		service, namespace string
		port               int
		path               string
		useV2, useProxy    bool
	}
	v3 := want{service: "kubecost-frontend", namespace: "kubecost", port: 9090, path: "/model/allocation"}
	v2 := want{service: "kubecost-cost-analyzer", namespace: "kubecost", port: 9090, path: "/model/allocation", useV2: true}
	oc := want{service: "opencost", namespace: "opencost", port: 9003, path: "/allocation/compute"}
	explicit := []string{"--service-name=svc", "--service-port=1234", "--kubecost-namespace=ns", "--allocation-path=/a"}
	custom := want{service: "svc", namespace: "ns", port: 1234, path: "/a"}
	with := func(w want, f func(*want)) want { f(&w); return w }

	tests := []struct {
		name    string
		env     map[string]string
		args    []string
		want    want
		wantErr string
	}{
		{name: "v3", want: v3},
		{name: "v3 release", args: []string{"-r", "rel"}, want: with(v3, func(w *want) { w.service, w.namespace = "rel-frontend", "rel" })},
		{name: "v2", args: []string{"--use-v2"}, want: v2},
		{name: "opencost", args: []string{"--opencost"}, want: oc},
		{name: "explicit v3", args: explicit, want: custom},
		{name: "explicit v2", args: append([]string{"--use-v2"}, explicit...), want: with(custom, func(w *want) { w.useV2 = true })},
		{name: "explicit opencost", args: append([]string{"--opencost"}, explicit...), want: custom},
		{name: "explicit value equal to default", args: []string{"--opencost", "--service-port=9090"}, want: with(oc, func(w *want) { w.port = 9090 })},
		{name: "env v2", env: map[string]string{"KUBECTL_COST_USE_V2": "true"}, want: v2},
		{name: "env proxy", env: map[string]string{"KUBECTL_COST_USE_PROXY": "1"}, want: with(v3, func(w *want) { w.useProxy = true })},
		{name: "empty env", env: map[string]string{"KUBECTL_COST_USE_V2": "", "KUBECTL_COST_USE_PROXY": ""}, want: v3},
		{name: "flag beats env", env: map[string]string{"KUBECTL_COST_USE_V2": "true", "KUBECTL_COST_USE_PROXY": "true"}, args: []string{"--use-v2=false", "--use-proxy=false"}, want: v3},
		{name: "opencost beats env", env: map[string]string{"KUBECTL_COST_USE_V2": "true"}, args: []string{"--opencost"}, want: oc},
		{name: "opencost with flag", args: []string{"--opencost", "--use-v2"}, wantErr: "cannot be used together"},
		{name: "opencost with flag and env", env: map[string]string{"KUBECTL_COST_USE_V2": "true"}, args: []string{"--opencost", "--use-v2"}, wantErr: "cannot be used together"},
		{name: "bad env v2", env: map[string]string{"KUBECTL_COST_USE_V2": "yes please"}, wantErr: "KUBECTL_COST_USE_V2"},
		{name: "bad env proxy", env: map[string]string{"KUBECTL_COST_USE_PROXY": "nope"}, wantErr: "KUBECTL_COST_USE_PROXY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("KUBECTL_COST_USE_V2", tt.env["KUBECTL_COST_USE_V2"])
			t.Setenv("KUBECTL_COST_USE_PROXY", tt.env["KUBECTL_COST_USE_PROXY"])

			var o QueryBackendOptions
			cmd := &cobra.Command{}
			AddQueryBackendOptionsFlags(cmd, &o)
			if cmd.Flags().Changed("use-v2") || cmd.Flags().Changed("use-proxy") {
				t.Fatal("environment variable marked a flag as Changed")
			}
			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatal(err)
			}

			// Errors are all reported before Complete touches the cluster.
			if tt.wantErr != "" {
				if err := o.Complete(nil); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Complete() = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if o.envErr != nil {
				t.Fatal(o.envErr)
			}
			if err := o.applyDefaults(); err != nil {
				t.Fatal(err)
			}
			got := want{o.ServiceName, o.KubecostNamespace, o.ServicePort, o.AllocationPath, o.UseV2, o.UseProxy}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if o.PredictSpecCostPath != "/model/prediction/speccost" {
				t.Errorf("predict path = %q", o.PredictSpecCostPath)
			}
		})
	}
}

func TestCheckBackendService(t *testing.T) {
	svc := func(name string) runtime.Object {
		return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "kubecost"}}
	}
	forbidden := apierrors.NewForbidden(schema.GroupResource{Resource: "services"}, "x", errors.New("no"))

	tests := []struct {
		name     string
		services []runtime.Object
		useV2    bool
		getErr   error
		wantErr  []string
	}{
		{name: "v3 found", services: []runtime.Object{svc("kubecost-frontend")}},
		{name: "v2 found", services: []runtime.Object{svc("kubecost-cost-analyzer")}, useV2: true},
		{name: "v2 installed", services: []runtime.Object{svc("kubecost-cost-analyzer")}, wantErr: []string{"found Kubecost v2 (service 'kubecost-cost-analyzer' in namespace 'kubecost')", "--use-v2", "KUBECTL_COST_USE_V2=true"}},
		{name: "v3 installed", services: []runtime.Object{svc("kubecost-frontend")}, useV2: true, wantErr: []string{"found Kubecost v3 (service 'kubecost-frontend'", "without --use-v2"}},
		{name: "neither", wantErr: []string{"not found", "--kubecost-namespace", "--release-name", "--service-name"}},
		{name: "forbidden", getErr: forbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clientset := fake.NewSimpleClientset(tt.services...)
			if tt.getErr != nil {
				clientset.PrependReactor("get", "services", func(k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, tt.getErr
				})
			}
			err := checkBackendService(context.Background(), clientset, "kubecost", "kubecost", tt.useV2)
			if (err != nil) != (tt.wantErr != nil) {
				t.Fatalf("error = %v", err)
			}
			for _, s := range tt.wantErr {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q does not mention %q", err, s)
				}
			}
		})
	}
}

func TestResolveTargetPort(t *testing.T) {
	pod := &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{Ports: []corev1.ContainerPort{{Name: "web", ContainerPort: 8080}}}}}}
	tests := []struct {
		name   string
		target intstr.IntOrString
		port   int
		want   int
	}{
		{name: "numeric", target: intstr.FromInt32(9001), port: 9090, want: 9001},
		{name: "named", target: intstr.FromString("web"), port: 9090, want: 8080},
		{name: "unknown name", target: intstr.FromString("nope"), port: 9090, want: 9090},
		{name: "unset", port: 9090, want: 9090},
		{name: "no matching service port", target: intstr.FromInt32(9001), port: 9003, want: 9003},
	}
	for _, tt := range tests {
		svc := &corev1.Service{Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 9090, TargetPort: tt.target}}}}
		if got := resolveTargetPort(svc, pod, tt.port); got != tt.want {
			t.Errorf("%s: got %d, want %d", tt.name, got, tt.want)
		}
	}
}
