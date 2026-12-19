package platform

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dokix2/dk/internal/coretools"
)

// ManagedPrefix is shared by shell startup and remote dk invocations.
// system and arch describe the target, not the machine opening the session.
func ManagedPrefix(system, arch string) string {
	prefix := "$HOME/.local/bin"
	if system == "darwin" {
		prefix = coretools.For(system, arch).Brew + "/bin:" + prefix
	}
	return prefix
}

// ShellInit uses fixed paths for the build target. Do not interpolate caller
// input into code intended for eval. HOME and PATH expand in the user's shell.
func ShellInit() string {
	prefix := ManagedPrefix(runtime.GOOS, runtime.GOARCH)
	return fmt.Sprintf(`case ":${PATH-}:" in
  ":%s:"*) ;;
  *) export PATH="%s${PATH:+:$PATH}" ;;
esac
hash -r 2>/dev/null || :
`, prefix, prefix)
}

// Put the known manager first for child commands (including credential
// helpers). Inventory intentionally uses the inherited order instead.
func ToolPath(home, name, path string) string {
	if coretools.Native.OS != "darwin" || !coretools.IsCore(name) || !coretools.Native.Owned(home, name) {
		return path
	}
	dir := filepath.Dir(coretools.Native.Expected(home, name))
	result := []string{dir}
	for _, entry := range filepath.SplitList(path) {
		if filepath.IsAbs(entry) && filepath.Clean(entry) != dir {
			result = append(result, entry)
		}
	}
	return strings.Join(result, string(filepath.ListSeparator))
}
