package views

import (
	"bytes"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersionTemplateShowsDevelopmentBuild(t *testing.T) {
	// Go does not record the commit in test binaries, so only the label is left.
	setBuildVersion(t, "", "")

	var out bytes.Buffer
	require.NoError(t, NewTemplate().Render(&out, "app-version", nil, nil))
	assert.Equal(t, "dev", out.String())
}

func TestVersionTemplateShowsBuildVersionAndShortCommit(t *testing.T) {
	setBuildVersion(t, "v1.2.3", "1234567890abcdef")

	var out bytes.Buffer
	require.NoError(t, NewTemplate().Render(&out, "app-version", nil, nil))
	assert.Equal(t, "v1.2.3 (1234567)", out.String())
}

func TestBuildVersionUsesModificationStatusOnlyForVCSCommit(t *testing.T) {
	info := &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "abcdef1234567890"},
		{Key: "vcs.modified", Value: "true"},
	}}
	assert.Equal(t, "v1.2.3 (1234567)", formatBuildVersion("v1.2.3", "1234567890abcdef", info))
	assert.Equal(t, "dev (abcdef1, modified)", formatBuildVersion("", "", info))
	info.Settings[1].Value = "false"
	assert.Equal(t, "dev (abcdef1)", formatBuildVersion("", "", info))
	assert.Equal(t, "dev", formatBuildVersion("", "", nil))
}

func setBuildVersion(t *testing.T, label, revision string) {
	t.Helper()
	originalVersion, originalCommit := version, commit
	t.Cleanup(func() { version, commit = originalVersion, originalCommit })
	version, commit = label, revision
}
