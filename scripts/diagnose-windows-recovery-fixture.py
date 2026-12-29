"""Overlay a read comparison on the native recovery test fixtures."""

import argparse
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("recovery_source", type=Path)
    source = parser.parse_args().recovery_source

    signature = "func hostSnapshot(t *testing.T) HostState {"
    comparison = """func hostSnapshot(t *testing.T) HostState {
	t.Helper()
	if os.Getenv("WEBMUX_TEST_PUBLICATION_FIXTURE_READS") != "1" {
		return publishedHostSnapshot(t)
	}
	state, err := withAuthenticatedHostState(testHostSession, testHostKey, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func publishedHostSnapshot(t *testing.T) HostState {"""
    # These tests deliberately exercise repair on read. Keep that path in both arms.
    call = "state := hostSnapshot(t)"
    published_call = "state := publishedHostSnapshot(t)"
    changes = [
        ("cache_test.go", signature, comparison),
        ("publication_test.go", call, published_call),
        ("publication_linux_test.go", call, published_call),
    ]
    updated = {}
    for name, old, new in changes:
        path = source / name
        data = path.read_bytes()
        if data.count(old.encode()) != 1:
            raise SystemExit(f"{path}: expected one exact fixture anchor")
        updated[path] = data.replace(old.encode(), new.encode(), 1)
    for path, data in updated.items():
        path.write_bytes(data)


if __name__ == "__main__":
    main()
