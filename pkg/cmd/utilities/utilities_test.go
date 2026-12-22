package utilities

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestBindFlagToEnv(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		args    []string
		want    bool
		wantErr bool
	}{
		{name: "unset or empty"},
		{name: "env sets default", env: "true", want: true},
		{name: "flag wins", env: "true", args: []string{"--use-v2=false"}},
		{name: "invalid", env: "maybe", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("KUBECTL_COST_USE_V2", tt.env)
			var got bool
			cmd := &cobra.Command{}
			cmd.Flags().BoolVar(&got, "use-v2", false, "")

			err := BindFlagToEnv(cmd, "use-v2")
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v", err)
			}
			if err != nil && !strings.Contains(err.Error(), "KUBECTL_COST_USE_V2") {
				t.Errorf("error %q does not name the variable", err)
			}
			if cmd.Flags().Changed("use-v2") {
				t.Error("flag marked as Changed")
			}
			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}

	if err := BindFlagToEnv(&cobra.Command{}, "missing"); err == nil {
		t.Error("expected an error for an unknown flag")
	}
}
