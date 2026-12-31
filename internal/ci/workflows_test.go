package ci

import (
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

type workflow struct {
	Concurrency struct {
		Group            string
		CancelInProgress string `yaml:"cancel-in-progress"`
	}
	On map[string]struct {
		Types []string
	} `yaml:"on"`
	Jobs map[string]struct {
		Needs       string
		If          string
		Uses        string
		Permissions map[string]string
		Steps       []struct {
			ID   string
			If   string
			Uses string
			Run  string
			With map[string]string
		}
	}
}

func readWorkflow(t *testing.T, path string) workflow {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", path))
	require.NoError(t, err)
	var result workflow
	require.NoError(t, yaml.Unmarshal(content, &result))
	return result
}

func TestDistributionRequiresCI(t *testing.T) {
	ci := readWorkflow(t, "ci.yml")
	require.Contains(t, ci.Jobs, "build")
	assert.Contains(t, ci.On, "push")
	assert.Contains(t, ci.On, "pull_request")
	assert.Contains(t, ci.On["release"].Types, "published")

	for _, step := range ci.Jobs["build"].Steps {
		if strings.HasPrefix(step.Uses, "actions/checkout@") {
			assert.NotContains(t, step.With, "ref", "CI checkout should use the event's default ref")
		}
	}

	for _, job := range []struct {
		name       string
		permission string
	}{
		{"publish", "packages"},
		{"release", "contents"},
	} {
		t.Run(job.name, func(t *testing.T) {
			gate := ci.Jobs[job.name]
			assert.Equal(t, "build", gate.Needs)
			assert.Equal(t, "./.github/workflows/"+job.name+".yml", gate.Uses)
			assert.Equal(t, "write", gate.Permissions[job.permission])
			assert.Equal(t, "needs.build.outputs."+job.name+" == 'true'", gate.If)

			called := readWorkflow(t, job.name+".yml")
			assert.Len(t, called.On, 1)
			assert.Contains(t, called.On, "workflow_call")
			for _, build := range called.Jobs {
				for _, step := range build.Steps {
					if strings.HasPrefix(step.Uses, "actions/checkout@") {
						assert.Equal(t, "${{ github.sha }}", step.With["ref"])
					}
				}
			}
		})
	}
}

func TestDistributionConcurrency(t *testing.T) {
	ci := readWorkflow(t, "ci.yml")
	assert.Equal(t, "ci-${{ github.event_name }}-${{ github.ref }}", ci.Concurrency.Group)
	assert.Equal(t, "${{ github.ref_type != 'tag' }}", ci.Concurrency.CancelInProgress)

	// A tag push and a published release share the image queue, while the
	// tag push publishes binaries through its own queue.
	publish := readWorkflow(t, "publish.yml")
	assert.Equal(t, "publish-${{ github.ref }}", publish.Concurrency.Group)
	assert.Equal(t, "${{ github.ref == 'refs/heads/main' }}", publish.Concurrency.CancelInProgress)
	release := readWorkflow(t, "release.yml")
	assert.Equal(t, "release-${{ github.ref }}", release.Concurrency.Group)
	assert.Equal(t, "false", release.Concurrency.CancelInProgress)
}

func TestDistributionEvents(t *testing.T) {
	ci := readWorkflow(t, "ci.yml")
	var script string
	for _, step := range ci.Jobs["build"].Steps {
		if step.ID == "distribute" {
			script = step.Run
			assert.Contains(t, step.If, "github.event_name == 'push' && !github.event.deleted")
			assert.Contains(t, step.If, "github.event_name == 'release'")
		}
	}
	require.NotEmpty(t, script)

	for _, test := range []struct {
		event, ref, want string
	}{
		{"push", "refs/heads/main", "publish=true\n"},
		{"push", "refs/heads/Main", ""},
		{"push", "refs/heads/feature", ""},
		{"push", "refs/tags/v1.2.3", "publish=true\nrelease=true\n"},
		{"push", "refs/tags/V1.2.3", ""},
		{"release", "refs/tags/v1.2.3", "publish=true\n"},
		{"release", "refs/tags/1.2.3", "publish=true\n"},
	} {
		t.Run(test.event+"/"+test.ref, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output")
			require.NoError(t, os.WriteFile(output, nil, 0600))
			cmd := workflowShell(t, script)
			cmd.Env = append(os.Environ(), "GITHUB_EVENT_NAME="+test.event, "GITHUB_REF="+test.ref, "GITHUB_OUTPUT="+output)
			logs, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", logs)
			content, err := os.ReadFile(output)
			require.NoError(t, err)
			assert.Equal(t, test.want, string(content))
		})
	}
}

func TestReleaseReusesOnlySuccessfulCIForItsCommit(t *testing.T) {
	ci := readWorkflow(t, "ci.yml")
	var script string
	for _, step := range ci.Jobs["build"].Steps {
		if step.ID == "prior-ci" {
			script = step.Run
			assert.Contains(t, step.If, "github.event_name == 'release'")
			assert.Contains(t, step.If, "steps.distribute.outputs.release == 'true'")
			assert.Contains(t, step.Run, "actions/workflows/ci.yml/runs")
			assert.Contains(t, step.Run, `head_sha="$GITHUB_SHA"`)
			assert.Contains(t, step.Run, "status=success")
			assert.Contains(t, step.Run, "event=push")
		}
	}
	require.NotEmpty(t, script)

	for _, test := range []struct {
		name, result, status, want string
	}{
		{"matching run", "true", "0", "passed=true\n"},
		{"no matching run", "false", "0", ""},
		{"API error", "true", "1", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output")
			require.NoError(t, os.WriteFile(output, nil, 0600))
			stub := `gh() { printf '%s\n' "$MOCK_RESULT"; return "$MOCK_STATUS"; }`
			cmd := workflowShell(t, stub+"\n"+script)
			cmd.Env = append(os.Environ(), "GITHUB_OUTPUT="+output, "MOCK_RESULT="+test.result, "MOCK_STATUS="+test.status)
			logs, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", logs)
			content, err := os.ReadFile(output)
			require.NoError(t, err)
			assert.Equal(t, test.want, string(content))
		})
	}
}

func workflowShell(t *testing.T, script string) *exec.Cmd {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required to run the workflow script")
	}
	return exec.CommandContext(t.Context(), bash, "-ec", script)
}

func TestImageTagAndBuilderToolchain(t *testing.T) {
	module, err := os.ReadFile("../../go.mod")
	require.NoError(t, err)
	dockerfile, err := os.ReadFile("../../Dockerfile")
	require.NoError(t, err)
	readme, err := os.ReadFile("../../README.md")
	require.NoError(t, err)

	var moduleVersion string
	for _, line := range strings.Split(string(module), "\n") {
		if strings.HasPrefix(line, "go ") {
			moduleVersion = strings.TrimPrefix(line, "go ")
			break
		}
	}
	require.True(t, version.IsValid("go"+moduleVersion), "invalid Go version %q", moduleVersion)
	assert.GreaterOrEqual(t, version.Compare("go"+moduleVersion, "go1.26.12"), 0)
	assert.Contains(t, string(dockerfile), "golang:"+moduleVersion+"-alpine")
	tagLineFound := false
	for _, line := range strings.Split(string(readme), "\n") {
		if strings.HasPrefix(line, "- `ghcr.io/jusoaresg/gorgon:") && strings.Contains(line, "releases") {
			tagLineFound = true
			assert.Contains(t, line, "ghcr.io/jusoaresg/gorgon:0.3.0")
			assert.NotContains(t, line, "ghcr.io/jusoaresg/gorgon:v")
		}
	}
	assert.True(t, tagLineFound, "missing release image tags in README")
}
