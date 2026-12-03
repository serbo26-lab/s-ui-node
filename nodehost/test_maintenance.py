"""Exercise host maintenance without rebooting or swapping the CI runner."""
import importlib.util
import json
import os
import tempfile
import types
import unittest
from pathlib import Path
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('maintenance', Path(__file__).with_name('maintenance.py'))
maintenance = importlib.util.module_from_spec(spec)
spec.loader.exec_module(maintenance)


class MaintenanceTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix='node-maintenance-', dir='/var/lib')
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.host = self.root / 'host'
        self.calls = []
        self.boot = 'fixture-boot-a'
        self.pending = False
        original_read = Path.read_text

        def read(path, *args, **kwargs):
            if str(path) == '/proc/sys/kernel/random/boot_id':
                return self.boot
            if str(path) == '/proc/swaps':
                return 'Filename Type Size Used Priority\n' + str(self.host / 'swapfile') + ' file 100 0 -2\n'
            return original_read(path, *args, **kwargs)

        def command(*args, **kwargs):
            self.calls.append(args)
            if args[0] == 'stat':
                return 'xfs'
            if args[0] == 'systemd-escape':
                return 'fixture-node.swap'
            return ''

        for context in (
            patch.object(maintenance, 'HOST_ROOT', self.host),
            patch.object(maintenance, 'JOURNAL_CONFIG', self.root / 'journal.conf'),
            patch.object(maintenance, 'host_command', command),
            patch.object(Path, 'read_text', read),
            patch.object(maintenance.subprocess, 'run', side_effect=lambda *a, **k: types.SimpleNamespace(returncode=0 if self.pending else 3)),
        ):
            context.start()
            self.addCleanup(context.stop)

    def test_ten_percent_and_low_disk(self):
        self.assertEqual(maintenance.swap_size(1050 << 20), 105 << 20)
        self.assertEqual(maintenance.swap_size((1050 << 20) + 999), 105 << 20)
        with self.assertRaises(RuntimeError):
            maintenance.swap_size(100 << 20)

    def test_host_lock_reuses_one_owned_directory(self):
        with maintenance.host_lock():
            marker = (self.host / 'owner').read_text()
        with maintenance.host_lock():
            self.assertEqual((self.host / 'owner').read_text(), marker)
        (self.host / 'owner').write_text('foreign')
        with self.assertRaises(RuntimeError):
            maintenance.host_lock()

    def test_journal_is_bounded_and_idempotent(self):
        maintenance.configure_node_journal()
        before = list(self.calls)
        maintenance.configure_node_journal()
        self.assertEqual(self.calls, before)
        settings = (self.root / 'journal.conf').read_text()
        for expected in ('SystemMaxUse=64M', 'RuntimeMaxUse=16M', 'MaxRetentionSec=7day', 'ForwardToSyslog=no'):
            self.assertIn(expected, settings)
        (self.root / 'journal.conf').write_text('foreign settings')
        with self.assertRaises(RuntimeError):
            maintenance.configure_node_journal()

    def test_symlinks_and_shared_files_are_rejected(self):
        source = self.root / 'foreign'
        source.write_text('preserve')
        link = self.root / 'link'
        link.symlink_to(source)
        with self.assertRaises(RuntimeError):
            maintenance.host_write(link, 'replace')
        link.unlink()
        os.link(source, link)
        with self.assertRaises(RuntimeError):
            maintenance.host_write(link, 'replace')
        self.assertEqual(source.read_text(), 'preserve')

    def test_swap_size_is_fixed_and_one_file_is_reused(self):
        def create(path, size):
            with path.open('wb') as stream:
                stream.truncate(size)
            path.chmod(0o600)

        (self.root / 'units').mkdir()
        with maintenance.host_lock(), patch.object(maintenance, 'create_node_swap', side_effect=create) as created, \
                patch.object(maintenance.os, 'statvfs', return_value=types.SimpleNamespace(f_bavail=1000, f_frsize=1 << 20)), \
                patch.object(maintenance, 'SYSTEMD_UNITS', self.root / 'units'):
            self.assertEqual(maintenance.configure_node_swap(), 100 << 20)
            self.assertEqual(maintenance.configure_node_swap(), 100 << 20)
            self.assertEqual(created.call_count, 1)
            self.assertEqual(json.loads((self.host / 'swap.json').read_text())['size'], 100 << 20)

    def test_failed_swap_creation_does_not_publish_a_partial_file(self):
        def command(*args):
            if args[0] == 'stat':
                return 'xfs'
            raise RuntimeError('mkswap failed')

        with maintenance.host_lock():
            target = self.host / 'swapfile'
            with patch.object(maintenance.os, 'posix_fallocate', side_effect=OSError('allocation failed')), \
                    patch.object(maintenance, 'host_command', side_effect=command):
                with self.assertRaises(RuntimeError):
                    maintenance.create_node_swap(target, 16 << 20)
            self.assertFalse(target.exists())
            self.assertFalse(target.with_suffix('.new').exists())

    def test_duplicate_reboot_is_not_rescheduled_after_lost_reply_or_boot(self):
        request = {'request_key': 'fixture-reboot-0001', 'requested_at': 1000}
        with patch.object(maintenance.time, 'time', return_value=1001):
            self.assertTrue(maintenance.request_node_reboot(request, 7, 'a' * 32)['accepted'])
            self.assertTrue(maintenance.request_node_reboot(request, 7, 'a' * 32)['accepted'])
            self.boot = 'fixture-boot-b'
            self.assertTrue(maintenance.request_node_reboot(request, 7, 'a' * 32)['rebooted'])
        self.assertEqual(sum(call[0] == 'systemd-run' for call in self.calls), 1)

    def test_pending_reboot_cannot_be_replaced_and_expired_requests_fail(self):
        request = {'request_key': 'fixture-reboot-0001', 'requested_at': 1000}
        with patch.object(maintenance.time, 'time', return_value=1001):
            maintenance.request_node_reboot(request, 7, 'a' * 32)
            self.pending = True
            with self.assertRaises(RuntimeError):
                maintenance.request_node_reboot({**request, 'request_key': 'fixture-reboot-0002'}, 8, 'b' * 32)
        with patch.object(maintenance.time, 'time', return_value=1400):
            with self.assertRaises(RuntimeError):
                maintenance.request_node_reboot(request, 7, 'a' * 32)


if __name__ == '__main__':
    unittest.main()
