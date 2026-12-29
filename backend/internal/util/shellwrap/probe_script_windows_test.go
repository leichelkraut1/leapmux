package shellwrap

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrepareProbeScript_LongPosixScriptUsesAFile(t *testing.T) {
	t.Parallel()
	script := strings.Repeat("printf '%s\\n' 'a line of the probe'\n", 260) + "printf '%s\\n' complete\n"
	require.Greater(t, len(script), 9000)

	wrapped, cleanup, err := PrepareProbeScript("bash", script)
	require.NoError(t, err)
	require.NotNil(t, cleanup)
	quoted, found := strings.CutPrefix(wrapped, ". ")
	require.True(t, found)
	assert.NotContains(t, quoted, `\`)
	path := filepath.FromSlash(strings.Trim(quoted, "'"))
	assert.FileExists(t, path)

	bash := gitBash()
	if bash != "" {
		output, runErr := exec.CommandContext(t.Context(), bash, "-c", wrapped).CombinedOutput()
		require.NoError(t, runErr, string(output))
		assert.True(t, strings.HasSuffix(string(output), "complete\n"))
	}
	cleanup()
	assert.NoDirExists(t, filepath.Dir(path))
}

func TestPrepareProbeScript_ShortPosixScriptStaysOnTheCommandLine(t *testing.T) {
	t.Parallel()
	script := strings.Repeat("x", windowsProbeScriptLimit)
	wrapped, cleanup, err := PrepareProbeScript("bash", script)
	require.NoError(t, err)
	assert.Equal(t, script, wrapped)
	assert.Nil(t, cleanup)
}

// gitBash finds the bash of Git for Windows through its git.exe. The bash.exe
// on PATH can be the launcher of WSL.
func gitBash() string {
	git, err := exec.LookPath("git")
	if err != nil {
		return ""
	}
	bash, err := exec.LookPath(filepath.Join(filepath.Dir(filepath.Dir(git)), "bin", "bash.exe"))
	if err != nil {
		return ""
	}
	return bash
}
