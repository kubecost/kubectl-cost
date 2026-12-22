package cmd

import (
	"fmt"
	"runtime/debug"

	"github.com/spf13/cobra"
	"k8s.io/cli-runtime/pkg/genericclioptions"
)

const versionFormat = `kubectl cost version info
    Version:      %s
    Git Commit:   %s
    Git State:    %s
    Commit Date:  %s
    Go Version:   %s
    Platform:     %s/%s
`

const versionUnknown = "unknown"

// formatVersion renders the build information embedded in the binary by the
// Go toolchain. info may be nil, and any value missing from it is reported as
// "unknown".
func formatVersion(info *debug.BuildInfo) string {
	var version, goVersion string
	settings := map[string]string{}
	if info != nil {
		version = info.Main.Version
		goVersion = info.GoVersion
		for _, s := range info.Settings {
			settings[s.Key] = s.Value
		}
	}

	var state string
	switch settings["vcs.modified"] {
	case "true":
		state = "dirty"
	case "false":
		state = "clean"
	}

	orUnknown := func(s string) string {
		if s == "" {
			return versionUnknown
		}
		return s
	}

	return fmt.Sprintf(versionFormat,
		orUnknown(version),
		orUnknown(settings["vcs.revision"]),
		orUnknown(state),
		orUnknown(settings["vcs.time"]),
		orUnknown(goVersion),
		orUnknown(settings["GOOS"]),
		orUnknown(settings["GOARCH"]),
	)
}

func newCmdVersion(streams genericclioptions.IOStreams) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "version",
		Short: "view installed version of kubectl cost",
		RunE: func(c *cobra.Command, args []string) error {
			// ReadBuildInfo returns a nil info when it is not available.
			info, _ := debug.ReadBuildInfo()
			fmt.Fprint(streams.ErrOut, formatVersion(info))

			return nil
		},
	}

	return cmd
}
