package orchestrator

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vnovick/itervox/internal/config"
)

func TestExpandProfileIncludes(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "docs", "shared"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "shared", "role.md"), []byte("CORE"), 0o644))

	p, err := expandProfileIncludes(config.AgentProfile{
		Soul:         "<!-- include: docs/shared/role.md -->",
		Instructions: "overlay\n<!-- include: docs/shared/role.md -->",
	}, root, config.IncludeWorkflowSchemaVersion)
	require.NoError(t, err)
	assert.Equal(t, "CORE", p.Soul)
	assert.Equal(t, "overlay\nCORE", p.Instructions)
}

func TestExpandProfileIncludes_NamesTheField(t *testing.T) {
	_, err := expandProfileIncludes(config.AgentProfile{
		Instructions: "<!-- include: missing.md -->",
	}, t.TempDir(), config.IncludeWorkflowSchemaVersion)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "instructions_file")
}

func TestExpandProfileIncludes_PlainProfileNeedsNoWorkspace(t *testing.T) {
	in := config.AgentProfile{Soul: "s", Instructions: "i"}
	out, err := expandProfileIncludes(in, "", config.MinWorkflowSchemaVersion)
	require.NoError(t, err)
	assert.Equal(t, in, out)
}

func TestExpandProfileIncludes_RequiresSchema3(t *testing.T) {
	_, err := expandProfileIncludes(config.AgentProfile{
		Instructions: "<!-- include: docs/shared/role.md -->",
	}, t.TempDir(), config.MinWorkflowSchemaVersion)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "itervox_schema_version: 3")
}
