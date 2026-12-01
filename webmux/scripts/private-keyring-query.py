"""Read only an owned private Secret Service's collection readiness."""

import sys
import time
from contextlib import suppress


class OwnerMismatch(Exception):
    pass


class InvalidState(Exception):
    pass


def read_locked(call, expected_pid):
    bus = ("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus")
    owner = call(*bus, "GetNameOwner", "(s)", ("org.freedesktop.secrets",), "(s)")
    pid = call(*bus, "GetConnectionUnixProcessID", "(s)", (owner,), "(u)")
    if pid != expected_pid:
        raise OwnerMismatch()
    # Complete a service method on this connection before reading properties.
    # A fresh properties-only caller can reach GNOME's PKCS#11 client lookup
    # before its client record exists. No secret, unlock or prompt is requested.
    call(
        owner,
        "/org/freedesktop/secrets",
        "org.freedesktop.Secret.Service",
        "ReadAlias",
        "(s)",
        ("login",),
        "(o)",
    )
    locked = call(
        owner,
        "/org/freedesktop/secrets/collection/login",
        "org.freedesktop.DBus.Properties",
        "Get",
        "(ss)",
        ("org.freedesktop.Secret.Collection", "Locked"),
        "(v)",
    )
    if type(locked) is not bool:
        raise InvalidState()
    # Pin the unique owner throughout the read, including the final admission.
    if call(*bus, "GetNameOwner", "(s)", ("org.freedesktop.secrets",), "(s)") != owner:
        raise OwnerMismatch()
    return locked


def main():
    if len(sys.argv) != 4:
        return 64
    try:
        address, expected_pid, timeout_ms = (
            sys.argv[1],
            int(sys.argv[2]),
            int(sys.argv[3]),
        )
        if (
            not address.startswith("unix:path=")
            or expected_pid <= 0
            or not 1 <= timeout_ms <= 2000
        ):
            return 64
    except ValueError:
        return 64
    try:
        from gi.repository import Gio, GLib
    except ImportError:
        # Never import from the operator's Python environment or keyring.
        return 70
    deadline = time.monotonic() + timeout_ms / 1000
    connection = None
    try:
        connection = Gio.DBusConnection.new_for_address_sync(
            address,
            Gio.DBusConnectionFlags.AUTHENTICATION_CLIENT
            | Gio.DBusConnectionFlags.MESSAGE_BUS_CONNECTION,
            None,
            None,
        )

        def call(destination, obj, interface, method, signature, arguments, reply):
            remaining = int((deadline - time.monotonic()) * 1000)
            if remaining <= 0:
                raise TimeoutError()
            result = connection.call_sync(
                destination,
                obj,
                interface,
                method,
                GLib.Variant(signature, arguments),
                GLib.VariantType.new(reply),
                Gio.DBusCallFlags.NO_AUTO_START,
                remaining,
                None,
            )
            return result.unpack()[0]

        print("b true" if read_locked(call, expected_pid) else "b false")
        return 0
    except OwnerMismatch:
        return 77
    except InvalidState:
        return 78
    except Exception:  # noqa: BLE001 -- Never expose private D-Bus exception text.
        # D-Bus exception text can contain private service data. Fixed statuses
        # are sufficient; the parent also bounds and owns this helper process.
        return 1
    finally:
        if connection is not None:
            with suppress(Exception):
                connection.close_sync(None)


if __name__ == "__main__":
    sys.exit(main())
