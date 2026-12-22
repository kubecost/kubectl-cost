package cmd

import (
	"runtime/debug"
	"testing"
)

func TestFormatVersion(t *testing.T) {
	full := func(modified string) *debug.BuildInfo {
		return &debug.BuildInfo{
			GoVersion: "go1.26.0",
			Main:      debug.Module{Version: "v0.7.0"},
			Settings: []debug.BuildSetting{
				{Key: "GOOS", Value: "linux"},
				{Key: "GOARCH", Value: "amd64"},
				{Key: "vcs.revision", Value: "abc123"},
				{Key: "vcs.time", Value: "2026-01-02T03:04:05Z"},
				{Key: "vcs.modified", Value: modified},
			},
		}
	}
	allUnknown := `kubectl cost version info
    Version:      unknown
    Git Commit:   unknown
    Git State:    unknown
    Commit Date:  unknown
    Go Version:   unknown
    Platform:     unknown/unknown
`

	cases := []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{
			name: "clean",
			info: full("false"),
			want: `kubectl cost version info
    Version:      v0.7.0
    Git Commit:   abc123
    Git State:    clean
    Commit Date:  2026-01-02T03:04:05Z
    Go Version:   go1.26.0
    Platform:     linux/amd64
`,
		},
		{
			name: "dirty",
			info: full("true"),
			want: `kubectl cost version info
    Version:      v0.7.0
    Git Commit:   abc123
    Git State:    dirty
    Commit Date:  2026-01-02T03:04:05Z
    Go Version:   go1.26.0
    Platform:     linux/amd64
`,
		},
		{name: "nil", info: nil, want: allUnknown},
		{name: "empty", info: &debug.BuildInfo{}, want: allUnknown},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := formatVersion(c.info); got != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}
