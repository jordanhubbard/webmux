#!/bin/sh
set -eu

source=$1
destination=$2
identity=${WEBMUX_MACOS_SIGN_IDENTITY:-}
require_stable=${WEBMUX_MACOS_REQUIRE_STABLE_SIGN:-0}
identifier=com.webmux.cli.client

fail() {
    printf '%s\n' "$1" >&2
    exit 1
}

requirement() {
    /usr/bin/codesign --display --requirements - "$1" 2>&1 | sed -n 's/^designated => //p'
}

if [ "$require_stable" = 1 ] && { [ -z "$identity" ] || [ "$identity" = - ]; }; then
    fail 'Configure WEBMUX_MACOS_SIGN_IDENTITY with a Developer ID Application identity.'
fi

# Stage on the destination filesystem to replace the client atomically.
stage=$(mktemp -d "$(dirname "$destination")/.webmux-client.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
candidate=$stage/webmux-client
install -m 0755 "$source" "$candidate"

if [ -n "$identity" ] && [ "$identity" != - ]; then
    /usr/bin/codesign --force --options runtime --timestamp --identifier "$identifier" --sign "$identity" "$candidate"
    /usr/bin/codesign --verify --strict "$candidate"
    if [ "$require_stable" = 1 ]; then
        /usr/bin/codesign --verify --strict "-R=identifier \"$identifier\" and anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13] exists" "$candidate"
    fi
fi

if [ -e "$destination" ]; then
    [ -f "$destination" ] || fail 'The existing WebMux client path must identify a file.'
    display=$(/usr/bin/codesign --display --verbose=4 "$destination" 2>&1 || :)
    if printf '%s\n' "$display" | grep -Eq '^Authority=|^TeamIdentifier=[^[:space:]]+$'; then
        previous=$(requirement "$destination")
        next=$(requirement "$candidate")
        if [ -z "$previous" ] || [ -z "$next" ] ||
            ! /usr/bin/codesign --verify --strict "-R=$previous" "$candidate" ||
            ! /usr/bin/codesign --verify --strict "-R=$next" "$destination"; then
            fail 'The replacement does not match the installed WebMux client signing identity. Use the same WEBMUX_MACOS_SIGN_IDENTITY to retain macOS trust.'
        fi
    fi
fi

mv -fh "$candidate" "$destination"
