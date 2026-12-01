"""Protocol and privacy controls; native encrypted-service tests run separately."""

import contextlib
import importlib.util
import io
import pathlib
import sys
import types
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location(
    "private_keyring_query",
    pathlib.Path(__file__).with_name("private-keyring-query.py"),
)
query = importlib.util.module_from_spec(spec)
spec.loader.exec_module(query)


class ReadinessQueryTests(unittest.TestCase):
    def observe(self, *, locked=False, pid=400, changed_owner=False):
        calls = []

        def call(destination, obj, interface, method, signature, arguments, reply):
            calls.append((destination, method, arguments))
            if method == "GetNameOwner":
                return ":1.9" if len(calls) == 1 or not changed_owner else ":1.10"
            if method == "GetConnectionUnixProcessID":
                self.assertEqual(arguments, (":1.9",))
                return pid
            self.assertEqual(destination, ":1.9")
            if method == "ReadAlias":
                self.assertEqual(arguments, ("login",))
                return "/org/freedesktop/secrets/collection/login"
            if method == "Get":
                self.assertEqual(calls[-2][1], "ReadAlias")
                self.assertEqual(
                    arguments, ("org.freedesktop.Secret.Collection", "Locked")
                )
                return locked
            self.fail("Unexpected protocol method")

        return call, calls

    def test_primes_one_unique_owner_before_property_and_rechecks_owner_after(self):
        for locked in (False, True):
            call, calls = self.observe(locked=locked)
            self.assertIs(query.read_locked(call, 400), locked)
            self.assertEqual(
                [c[1] for c in calls],
                [
                    "GetNameOwner",
                    "GetConnectionUnixProcessID",
                    "ReadAlias",
                    "Get",
                    "GetNameOwner",
                ],
            )

    def test_foreign_pid_never_reaches_service_or_property(self):
        call, calls = self.observe(pid=401)
        with self.assertRaises(query.OwnerMismatch):
            query.read_locked(call, 400)
        self.assertEqual(len(calls), 2)

    def test_owner_change_during_read_refuses_admission(self):
        call, _ = self.observe(changed_owner=True)
        with self.assertRaises(query.OwnerMismatch):
            query.read_locked(call, 400)

    def test_only_typed_boolean_state_is_accepted(self):
        for invalid in (0, 1, "false", None):
            call, _ = self.observe(locked=invalid)
            with self.assertRaises(query.InvalidState):
                query.read_locked(call, 400)

    def test_cli_bounds_refuse_before_any_connection(self):
        for arguments in (
            [],
            ["unix:path=/synthetic", "400", "0"],
            ["unix:path=/synthetic", "400", "2001"],
            ["unix:path=/synthetic", "0", "2000"],
            ["tcp:host=localhost", "400", "2000"],
        ):
            with patch.object(sys, "argv", ["query", *arguments]):
                self.assertEqual(query.main(), 64)

    def test_missing_system_binding_has_fixed_status_and_no_raw_output(self):
        with (
            patch.object(sys, "argv", ["query", "unix:path=/synthetic", "400", "2000"]),
            patch.dict(sys.modules, {"gi.repository": None}),
            contextlib.redirect_stdout(io.StringIO()) as out,
            contextlib.redirect_stderr(io.StringIO()) as err,
        ):
            self.assertEqual(query.main(), 70)
            self.assertEqual(out.getvalue() + err.getvalue(), "")

    def test_connection_exception_cannot_print_private_data(self):
        def fail(*_args):
            raise RuntimeError("private-canary-must-not-appear")

        gio = types.SimpleNamespace(
            DBusConnection=types.SimpleNamespace(new_for_address_sync=fail),
            DBusConnectionFlags=types.SimpleNamespace(
                AUTHENTICATION_CLIENT=1, MESSAGE_BUS_CONNECTION=2
            ),
        )
        repository = types.ModuleType("gi.repository")
        repository.Gio, repository.GLib = gio, None
        with (
            patch.object(sys, "argv", ["query", "unix:path=/synthetic", "400", "2000"]),
            patch.dict(sys.modules, {"gi.repository": repository}),
            contextlib.redirect_stdout(io.StringIO()) as out,
            contextlib.redirect_stderr(io.StringIO()) as err,
        ):
            self.assertEqual(query.main(), 1)
            self.assertEqual(out.getvalue() + err.getvalue(), "")


if __name__ == "__main__":
    unittest.main()
