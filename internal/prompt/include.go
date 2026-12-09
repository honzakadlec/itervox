package prompt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/vnovick/itervox/internal/gitexec"
)

// MaxIncludeDepth bounds nested includes. A file included at depth
// MaxIncludeDepth may not include another.
const MaxIncludeDepth = 3

// includeDirective matches a whole line of the form
//
//	<!-- include: docs/shared/engineering/agents/implementer.md -->
//
// The directive is a Markdown comment so a file that is read without
// expansion (an editor, GitLab's viewer) still renders cleanly.
var includeDirective = regexp.MustCompile(`(?m)^[ \t]*<!--[ \t]*include:[ \t]*(\S+?)[ \t]*-->[ \t]*$`)

// HasIncludes reports whether text contains an include directive.
func HasIncludes(text string) bool { return includeDirective.MatchString(text) }

// ExpandIncludes replaces every include directive in text with the content of
// the named file, recursively. Paths are relative to root (the issue
// worktree) and must stay inside it after symlinks are resolved. Expansion
// runs before Liquid rendering, so included text can use the same bindings.
//
// A missing file is an error, never an empty include. When the missing path
// is an uninitialised submodule directory the error says so.
func ExpandIncludes(text, root string) (string, error) {
	if !includeDirective.MatchString(text) {
		return text, nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("include: resolve root %q: %w", root, err)
	}
	return expandIncludes(text, realRoot, nil)
}

func expandIncludes(text, realRoot string, stack []string) (string, error) {
	var firstErr error
	out := includeDirective.ReplaceAllStringFunc(text, func(match string) string {
		if firstErr != nil {
			return match
		}
		rel := includeDirective.FindStringSubmatch(match)[1]
		body, err := readInclude(rel, realRoot, stack)
		if err != nil {
			firstErr = err
			return match
		}
		return body
	})
	if firstErr != nil {
		return "", firstErr
	}
	return out, nil
}

func readInclude(rel, realRoot string, stack []string) (string, error) {
	if len(stack) >= MaxIncludeDepth {
		return "", fmt.Errorf("include %q: nesting deeper than %d (%s)", rel, MaxIncludeDepth, strings.Join(stack, " -> "))
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("include %q: absolute paths are not allowed", rel)
	}
	joined := filepath.Join(realRoot, rel)
	resolved, err := filepath.EvalSymlinks(joined)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", missingIncludeError(rel, realRoot)
		}
		return "", fmt.Errorf("include %q: %w", rel, err)
	}
	if !within(realRoot, resolved) {
		return "", fmt.Errorf("include %q: resolves outside the workspace", rel)
	}
	for _, seen := range stack {
		if seen == resolved {
			return "", fmt.Errorf("include %q: cycle (%s -> %s)", rel, strings.Join(stack, " -> "), resolved)
		}
	}
	if err := checkSubmodulePin(realRoot, rel); err != nil {
		return "", err
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return "", fmt.Errorf("include %q: %w", rel, err)
	}
	body := strings.TrimSpace(string(data))
	return expandIncludes(body, realRoot, append(append([]string(nil), stack...), resolved))
}

// missingIncludeError names the likely cause when the first path element
// below the root is an empty directory, which is what an uninitialised
// submodule looks like.
func missingIncludeError(rel, realRoot string) error {
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	for i := len(parts) - 1; i >= 1; i-- {
		dir := filepath.Join(realRoot, filepath.Join(parts[:i]...))
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		if len(entries) == 0 {
			sub := filepath.ToSlash(filepath.Join(parts[:i]...))
			return fmt.Errorf("include %q: not found, and %s is empty: run `git submodule update --init %s` (after_create hook)", rel, sub, sub)
		}
		break
	}
	return fmt.Errorf("include %q: file not found in the workspace", rel)
}

func within(root, path string) bool {
	r, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

// checkSubmodulePin fails when rel lies inside a submodule whose checked-out
// commit differs from the one the worktree's branch records (`git submodule
// status` prefix "+", or "U" for a merge conflict). That happens when a branch
// merge moved the pin after the submodule was last updated; reading the file
// would silently use the old pin. A root that is not a git worktree, or a path
// outside any submodule, is not checked.
func checkSubmodulePin(realRoot, rel string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := gitexec.Command(ctx, realRoot, "submodule", "status").Output()
	if err != nil {
		return nil
	}
	target := filepath.ToSlash(filepath.Clean(rel))
	for _, line := range strings.Split(string(out), "\n") {
		if len(line) < 2 || (line[0] != '+' && line[0] != 'U') {
			continue
		}
		fields := strings.Fields(line[1:])
		if len(fields) < 2 {
			continue
		}
		sub := fields[1]
		if strings.HasPrefix(target, sub+"/") {
			return fmt.Errorf("include %q: submodule %s is not at the commit this branch records: run `git submodule update --init %s`", rel, sub, sub)
		}
	}
	return nil
}
