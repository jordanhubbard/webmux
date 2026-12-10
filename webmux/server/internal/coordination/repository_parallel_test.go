//go:build unix

package coordination

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRepositoryConfigAndHistoryShareDeadline(t *testing.T) {
	dir := repositoryFixture(t)
	expected, err := InspectRepository(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	fixture := t.TempDir()
	const wrapper = `#!/bin/sh
case "$6" in
	config) own=config; peer=history ;;
	rev-list) own=history; peer=config ;;
	*) exec "$WEBMUX_WITNESS_TEST_GIT" "$@" ;;
esac
: > "$WEBMUX_WITNESS_TEST_READY/$own"
while [ ! -f "$WEBMUX_WITNESS_TEST_READY/$peer" ]; do
	sleep 0.01
done
if [ "$own" = history ] && { [ "$GIT_NO_LAZY_FETCH" != 1 ] || [ "${GIT_ALLOW_PROTOCOL-unset}" != "" ]; }; then
	exit 3
fi
exec "$WEBMUX_WITNESS_TEST_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(fixture, "git"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_WITNESS_TEST_GIT", git)
	t.Setenv("WEBMUX_WITNESS_TEST_READY", fixture)
	t.Setenv("PATH", fixture+string(os.PathListSeparator)+os.Getenv("PATH"))
	got, err := InspectRepository(repositoryContext(t), dir)
	if err != nil || got == nil || *got != *expected {
		t.Fatalf("config and history did not verify within the shared deadline: %v, %v", got, err)
	}
}
