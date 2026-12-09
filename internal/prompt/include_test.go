package prompt_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vnovick/itervox/internal/gitexec"
	"github.com/vnovick/itervox/internal/prompt"
)

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
}

func TestExpandIncludes_NoDirectiveIsUnchanged(t *testing.T) {
	in := "plain {{ issue.title }}\n<!-- a comment -->\n"
	out, err := prompt.ExpandIncludes(in, t.TempDir())
	require.NoError(t, err)
	assert.Equal(t, in, out)
}

func TestExpandIncludes_NoDirectiveNeedsNoRoot(t *testing.T) {
	out, err := prompt.ExpandIncludes("plain", "/does/not/exist")
	require.NoError(t, err)
	assert.Equal(t, "plain", out)
}

func TestExpandIncludes_ReplacesDirectiveLine(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/shared/role.md", "CORE {{ workspace.base_branch }}\n")
	in := "before\n<!-- include: docs/shared/role.md -->\nafter"
	out, err := prompt.ExpandIncludes(in, root)
	require.NoError(t, err)
	assert.Equal(t, "before\nCORE {{ workspace.base_branch }}\nafter", out)
}

func TestExpandIncludes_BindingsRenderAfterExpansion(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "core.md", "base={{ workspace.base_branch }}")
	out, err := prompt.ExpandIncludes("<!-- include: core.md -->", root)
	require.NoError(t, err)
	rendered := prompt.RenderPromptOverlay(out, baseIssue(), nil, map[string]any{
		"workspace": map[string]any{"base_branch": "RCWOO5_0_6"},
	})
	assert.Equal(t, "base=RCWOO5_0_6", rendered)
}

func TestExpandIncludes_Nested(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.md", "A\n<!-- include: b.md -->")
	writeFile(t, root, "b.md", "B")
	out, err := prompt.ExpandIncludes("<!-- include: a.md -->", root)
	require.NoError(t, err)
	assert.Equal(t, "A\nB", out)
}

func TestExpandIncludes_DepthLimit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "l0.md", "<!-- include: l1.md -->")
	writeFile(t, root, "l1.md", "<!-- include: l2.md -->")
	writeFile(t, root, "l2.md", "end")
	// three files deep (l0, l1, l2) is the limit and allowed
	out, err := prompt.ExpandIncludes("<!-- include: l0.md -->", root)
	require.NoError(t, err)
	assert.Equal(t, "end", out)

	// a fourth level is rejected
	writeFile(t, root, "l2.md", "<!-- include: l3.md -->")
	writeFile(t, root, "l3.md", "end")
	_, err = prompt.ExpandIncludes("<!-- include: l0.md -->", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nesting deeper")
}

func TestExpandIncludes_Cycle(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.md", "<!-- include: b.md -->")
	writeFile(t, root, "b.md", "<!-- include: a.md -->")
	_, err := prompt.ExpandIncludes("<!-- include: a.md -->", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cycle")
}

func TestExpandIncludes_RejectsEscapes(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, outside, "secret.md", "SECRET")
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "link")))

	for name, directive := range map[string]string{
		"dotdot":   "<!-- include: ../" + filepath.Base(outside) + "/secret.md -->",
		"absolute": "<!-- include: " + filepath.Join(outside, "secret.md") + " -->",
		"symlink":  "<!-- include: link/secret.md -->",
	} {
		t.Run(name, func(t *testing.T) {
			out, err := prompt.ExpandIncludes(directive, root)
			require.Error(t, err)
			assert.NotContains(t, out, "SECRET")
		})
	}
}

func TestExpandIncludes_MissingFile(t *testing.T) {
	root := t.TempDir()
	_, err := prompt.ExpandIncludes("<!-- include: nope.md -->", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

func TestExpandIncludes_EmptySubmoduleDirNamesTheFix(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "docs", "shared"), 0o755))
	_, err := prompt.ExpandIncludes("<!-- include: docs/shared/engineering/agents/implementer.md -->", root)
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "git submodule update --init docs/shared"), err.Error())
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := gitexec.Command(context.Background(), dir, append([]string{
		"-c", "user.name=t", "-c", "user.email=t@t", "-c", "protocol.file.allow=always"}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

// submoduleFixture builds a repo with docs/shared as a submodule holding
// role.md, and returns the repo root and the submodule's origin repo.
func submoduleFixture(t *testing.T) (root, origin string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	origin = t.TempDir()
	git(t, origin, "init", "-q", "-b", "main")
	writeFile(t, origin, "role.md", "V1")
	git(t, origin, "add", "role.md")
	git(t, origin, "commit", "-q", "-m", "v1")

	root = t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	git(t, root, "submodule", "add", "-q", origin, "docs/shared")
	git(t, root, "commit", "-q", "-m", "wire")
	return root, origin
}

func TestExpandIncludes_SubmoduleAtRecordedPin(t *testing.T) {
	root, _ := submoduleFixture(t)
	out, err := prompt.ExpandIncludes("<!-- include: docs/shared/role.md -->", root)
	require.NoError(t, err)
	assert.Equal(t, "V1", out)
}

func TestExpandIncludes_SubmoduleMovedOffRecordedPin(t *testing.T) {
	root, origin := submoduleFixture(t)
	// the branch records V1, but the submodule checkout moves to V2
	writeFile(t, origin, "role.md", "V2")
	git(t, origin, "commit", "-q", "-am", "v2")
	git(t, filepath.Join(root, "docs", "shared"), "pull", "-q", "origin", "main")

	out, err := prompt.ExpandIncludes("<!-- include: docs/shared/role.md -->", root)
	require.Error(t, err)
	assert.NotContains(t, out, "V2")
	assert.Contains(t, err.Error(), "git submodule update --init docs/shared")
}
