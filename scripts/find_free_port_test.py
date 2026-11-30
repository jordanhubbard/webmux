"""Native socket controls for the port probe used by public Make startup."""
from __future__ import annotations

import importlib.util
from pathlib import Path
import socket
import subprocess
import sys
import unittest
from unittest import mock

SCRIPT = Path(__file__).with_name('find_free_port.py')
spec = importlib.util.spec_from_file_location('port_probe', SCRIPT)
assert spec is not None and spec.loader is not None
probe = importlib.util.module_from_spec(spec)
spec.loader.exec_module(probe)


class PortProbeTests(unittest.TestCase):
    def test_unused_port_is_available(self):
        with socket.socket() as listener:
            listener.bind(('127.0.0.1', 0))
            port = listener.getsockname()[1]
        self.assertTrue(probe.is_port_free(port, '127.0.0.1'))

    def test_live_listener_is_refused_even_with_reuseaddr(self):
        with socket.socket() as listener:
            listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            listener.bind(('127.0.0.1', 0))
            listener.listen(1)
            port = listener.getsockname()[1]
            self.assertFalse(probe.is_port_free(port, '127.0.0.1'))
            self.assertEqual(probe.find_free_port(port, '127.0.0.1', 1), -1)
            result = subprocess.run(
                [sys.executable, str(SCRIPT), str(port), '--host', '127.0.0.1', '--range', '1'],
                capture_output=True, text=True, check=False, timeout=5,
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(result.stdout, '')

    @unittest.skipIf(sys.platform == 'win32', 'POSIX TIME_WAIT listener-reuse policy')
    def test_recent_closed_connection_keeps_the_same_port(self):
        with socket.socket() as listener, socket.socket() as client:
            listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            listener.bind(('127.0.0.1', 0))
            listener.listen(1)
            port = listener.getsockname()[1]
            client.connect(('127.0.0.1', port))
            connection, _ = listener.accept()
            with connection:
                connection.shutdown(socket.SHUT_WR)
                self.assertEqual(client.recv(1), b'')
        # A real Go-style listener can reuse this address immediately. The old
        # raw bind probe used a stricter policy and incorrectly moved the port.
        with socket.socket() as control:
            control.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            control.bind(('127.0.0.1', port))
            control.listen(1)
        self.assertTrue(probe.is_port_free(port, '127.0.0.1'))
        result = subprocess.run(
            [sys.executable, str(SCRIPT), str(port), '--host', '127.0.0.1'],
            capture_output=True, text=True, check=False, timeout=5,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, f'{port}\n')
        self.assertEqual(result.stderr, '')

    def test_windows_probe_does_not_enable_address_sharing(self):
        with mock.patch.object(probe.sys, 'platform', 'win32'), mock.patch.object(probe.socket, 'socket') as factory:
            self.assertTrue(probe.is_port_free(8080, '127.0.0.1'))
            connection = factory.return_value.__enter__.return_value
            connection.setsockopt.assert_not_called()
            connection.bind.assert_called_once_with(('127.0.0.1', 8080))
            connection.listen.assert_called_once_with(1)


if __name__ == '__main__':
    unittest.main()
