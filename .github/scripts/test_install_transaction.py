"""Failure-injection checks for the shared installer; no host services are changed."""
import hashlib
import os
import shutil
import sqlite3
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
HELPER = ROOT / "install-transaction.sh"
BINARY = """#!/usr/bin/env python3
import os, sqlite3, sys
from pathlib import Path
kind = {kind!r}
command = sys.argv[1]
if command == '-v':
    print('1.6.10')
    sys.exit(9 if os.getenv('FAIL') == 'binary' and kind == 'new' else 0)
if command == 'verify-agents':
    sys.exit(1 if os.getenv('FAIL') == 'manifest' else 0)
if command == 'healthcheck':
    sys.exit(1 if os.getenv('FAIL') == 'health' and kind == 'new' else 0)
if command == 'migrate':
    folder = Path(os.environ['SUI_DB_FOLDER'])
    folder.mkdir(parents=True, exist_ok=True)
    db = sqlite3.connect(folder / 's-ui.db')
    db.execute('create table if not exists settings(value text)')
    db.execute("update settings set value='migrated'")
    db.commit()
    db.close()
    sys.exit(8 if os.getenv('FAIL') == 'migration' else 0)
"""
DRIVER = r'''
source "$HELPER"
sui_service() {
    echo "$1" >>"$FIXTURE/events"
    case $1 in
    active) [[ $(cat "$FIXTURE/state") == active ]] ;;
    enabled) [[ $(cat "$FIXTURE/enabled") == yes ]] ;;
    stop)
        if [[ $FAIL != still-running ]]; then echo stopped >"$FIXTURE/state"; fi
        ;;
    start)
        if [[ $FAIL == start ]] && grep -q "kind = 'new'" "$INSTALL/sui"; then return 1; fi
        echo active >"$FIXTURE/state"
        ;;
    enable) echo yes >"$FIXTURE/enabled" ;;
    disable) [[ -f $FIXTURE/unit ]] && echo no >"$FIXTURE/enabled" ;;
    reload) return 0 ;;
    esac
}
sleep() { :; }
configure() { [[ $FAIL != callback ]]; }
sui_install_transaction "$PACKAGE" "$INSTALL" "$FIXTURE/menu" "$FIXTURE/unit" "$INIT" configure
'''


class InstallationTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.install = self.root / "s-ui"
        self.package = self.root / "package"
        self.install.mkdir()
        self.package.mkdir()
        self.database = self.install / "db"
        self.database.mkdir()
        with sqlite3.connect(self.database / "s-ui.db") as db:
            db.execute("create table settings(value text)")
            db.execute("insert into settings values('original')")
        (self.database / "node-key").write_bytes(b"synthetic-private-key")
        self.old_db = (self.database / "s-ui.db").read_bytes()
        for kind, folder in [("old", self.install), ("new", self.package)]:
            binary = folder / "sui"
            binary.write_text(BINARY.format(kind=kind))
            binary.chmod(0o755)
            (folder / "s-ui.sh").write_text("#!/bin/bash\n# " + kind + " menu\n")
            (folder / "s-ui.service").write_text(kind + " unit\n")
            (folder / "s-ui.openrc").write_text("#!/bin/sh\n# " + kind + " openrc\n")
            (folder / "install-transaction.sh").write_bytes(HELPER.read_bytes())
        (self.root / "menu").write_bytes((self.install / "s-ui.sh").read_bytes())
        (self.root / "unit").write_bytes((self.install / "s-ui.service").read_bytes())
        (self.root / "state").write_text("active\n")
        (self.root / "enabled").write_text("yes\n")
        (self.install / "keep.txt").write_text("unmanaged")
        self.old_binary = (self.install / "sui").read_bytes()

    def run_install(self, failure="", init="systemd", external=False):
        env = dict(os.environ, HELPER=str(HELPER), FIXTURE=str(self.root),
                   PACKAGE=str(self.package), INSTALL=str(self.install), FAIL=failure, INIT=init)
        env.pop("SUI_DB_FOLDER", None)
        if external:
            env["SUI_DB_FOLDER"] = str(self.database)
        return subprocess.run(["bash", "-c", DRIVER], env=env, capture_output=True, timeout=15)

    def assert_recovered(self, result):
        self.assertNotEqual(result.returncode, 0, result.stdout.decode())
        self.assertEqual((self.install / "sui").read_bytes(), self.old_binary)
        self.assertEqual((self.database / "s-ui.db").read_bytes(), self.old_db)
        self.assertEqual((self.database / "node-key").read_bytes(), b"synthetic-private-key")
        self.assertIn(b"old menu", (self.root / "menu").read_bytes())
        self.assertEqual((self.root / "unit").read_text(), "old unit\n")
        self.assertEqual((self.root / "state").read_text(), "active\n")
        self.assertFalse(Path(str(self.install) + ".update-lock").exists())

    def test_renewal_state_survives_rollback_then_upgrade(self):
        folder = self.database / "panel-certificates"
        version = folder / "first"
        version.mkdir(parents=True)
        link = folder / "zone.test.current"
        link.symlink_to(version.name, target_is_directory=True)
        state = folder / "zone.test.json"
        state.write_text('{"Domain":"zone.test","Auto":true,"Pending":true}')
        state.chmod(0o600)
        expected = state.read_bytes()
        for failure in ("health", ""):
            with self.subTest(failure=failure):
                result = self.run_install(failure)
                if failure:
                    self.assert_recovered(result)
                else:
                    self.assertEqual(result.returncode, 0, result.stderr.decode())
                self.assertEqual(state.read_bytes(), expected)
                self.assertEqual(state.stat().st_mode & 0o777, 0o600)
                self.assertTrue(link.is_symlink() and link.samefile(version))

    def test_success_preserves_data_and_retains_snapshot(self):
        # A release must never install a packaged database over the live one.
        (self.package / "db").mkdir()
        (self.package / "db" / "s-ui.db").write_bytes(b"must-not-be-installed")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        with sqlite3.connect(self.database / "s-ui.db") as db:
            self.assertEqual(db.execute("select value from settings").fetchone()[0], "migrated")
        self.assertEqual((self.install / "keep.txt").read_text(), "unmanaged")
        self.assertEqual((self.database / "node-key").read_bytes(), b"synthetic-private-key")
        snapshots = list(self.root.glob(".s-ui-backup.*/installation/db/s-ui.db"))
        self.assertEqual(len(snapshots), 1)
        self.assertEqual(snapshots[0].read_bytes(), self.old_db)
        self.assertEqual(snapshots[0].parents[2].stat().st_mode & 0o777, 0o700)

    def test_failures_restore_binary_database_and_service_files(self):
        for failure in ["migration", "start", "health", "callback"]:
            with self.subTest(failure=failure):
                self.assert_recovered(self.run_install(failure))

    def test_rollback_preserves_private_unit_and_menu_modes(self):
        (self.root / "unit").chmod(0o600)
        (self.root / "menu").chmod(0o750)
        self.assert_recovered(self.run_install("migration"))
        self.assertEqual((self.root / "unit").stat().st_mode & 0o777, 0o600)
        self.assertEqual((self.root / "menu").stat().st_mode & 0o777, 0o750)

    def test_rollback_preserves_relative_service_and_menu_links(self):
        for name in ("unit", "menu"):
            original = self.root / name
            original.rename(self.root / (name + ".prior"))
            original.symlink_to(name + ".prior")
        self.assert_recovered(self.run_install("start"))
        for name in ("unit", "menu"):
            self.assertEqual(os.readlink(self.root / name), name + ".prior")

    def test_fresh_install_in_existing_directory_starts_and_preserves_prior_files(self):
        shutil.rmtree(self.install)
        self.install.mkdir()
        (self.install / "existing").write_text("keep")
        for name in ["menu", "unit"]:
            (self.root / name).unlink()
        (self.root / "state").write_text("stopped\n")
        (self.root / "enabled").write_text("no\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        self.assertEqual((self.install / "existing").read_text(), "keep")
        self.assertEqual((self.root / "state").read_text(), "active\n")
        self.assertEqual((self.root / "enabled").read_text(), "yes\n")

    def test_refuse_directory_in_place_of_menu_before_stopping(self):
        menu = self.root / "menu"
        menu.unlink()
        menu.mkdir()
        result = self.run_install()
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.root / "events").exists())
        self.assertFalse(list(menu.iterdir()))

    def test_running_service_prevents_replacement(self):
        self.assert_recovered(self.run_install("still-running"))
        events = (self.root / "events").read_text().splitlines()
        self.assertNotIn("start", events)
        self.assertNotIn("reload", events)

    def test_missing_database_link_target_prevents_installation(self):
        target = self.root / "unmounted"
        self.database.rename(self.root / "original")
        self.database.symlink_to(target, target_is_directory=True)
        self.assertNotEqual(self.run_install().returncode, 0)
        self.assertFalse(target.exists())
        self.assertFalse((self.root / "events").exists())

    def test_console_returns_installer_failure(self):
        source = (ROOT / "s-ui.sh").read_text()
        for name in ("install", "update"):
            with self.subTest(command=name):
                start = source.index("\n" + name + "() {")
                end = source.index("\n}", start) + 2
                script = "confirm() { :; }\nrun_installer() { return 7; }\n"
                script += source[start:end] + "\n" + name + " 0"
                result = subprocess.run(["bash", "-c", script], capture_output=True, timeout=5)
                self.assertEqual(result.returncode, 7, result.stderr.decode())

    def test_external_database_rollback(self):
        external = self.root / "external-db"
        self.database.rename(external)
        self.database = external
        self.assert_recovered(self.run_install("migration", external=True))

    def test_symlink_database_rollback(self):
        external = self.root / "external-db"
        self.database.rename(external)
        self.database.symlink_to(external, target_is_directory=True)
        self.assert_recovered(self.run_install("health"))

    def test_linked_database_file_is_rejected_before_stop(self):
        path = self.database / "s-ui.db"
        target = self.root / "external.sqlite"
        path.rename(target)
        path.symlink_to(target)
        result = self.run_install()
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.root / "events").exists())
        self.assertEqual(target.read_bytes(), self.old_db)

    def test_non_database_directory_is_rejected_before_stop(self):
        self.database = self.install
        result = self.run_install(external=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.root / "events").exists())

    def test_preflight_failure_does_not_stop_service(self):
        for failure in ["binary", "missing-file"]:
            with self.subTest(failure=failure):
                if failure == "missing-file":
                    (self.package / "s-ui.service").unlink()
                result = self.run_install(failure)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse((self.root / "events").exists())
                self.assertEqual((self.install / "sui").read_bytes(), self.old_binary)

    def test_interactive_settings_cannot_leave_default_credentials(self):
        source = (ROOT / "install.sh").read_text()
        body = source.split("config_after_install() {", 1)[1].split("\n}\n", 1)[0]
        body = body.replace("/usr/local/s-ui/sui", "fake_cli")
        script = r'''
set -e
t() { printf '%s' "$1"; }
fake_cli() {
    case "$1" in
        setting) touch "$SUI_DB_FOLDER/s-ui.db" ;;
        admin)
            [[ "$2" != "-show" ]] || return 0
            [[ "$2" == "-username" && -n "$3" && "$3" != "admin" ]] || return 1
            [[ "$4" == "-password-stdin" && "$#" == 4 ]] || return 1
            read -r password
            [[ ${#password} -ge 20 ]] || return 1
            echo generated >"$SUI_DB_FOLDER/result"
            ;;
    esac
}
config_after_install() {
''' + body + "\n}\nconfig_after_install\n"
        for answers in ("y\n8443\n\n\n\nn\n", "n\n", ""):
            with self.subTest(answers=answers), tempfile.TemporaryDirectory() as folder:
                env = dict(os.environ, SUI_DB_FOLDER=folder)
                result = subprocess.run(["bash", "-c", script], env=env, input=answers,
                                        text=True, capture_output=True, timeout=5)
                self.assertEqual(result.returncode, 0)
                self.assertTrue((Path(folder) / "result").is_file())

    def test_noninteractive_configuration_preserves_existing_database(self):
        source = (ROOT / "install.sh").read_text()
        body = source.split("config_after_install() {", 1)[1].split("\n}\n", 1)[0]
        script = "set -e\nt() { printf '%s' \"$1\"; }\nconfig_after_install() {" + body + "\n}\nconfig_after_install\n"
        env = dict(os.environ, SUI_DB_FOLDER=str(self.database))
        result = subprocess.run(["bash", "-c", script], env=env, stdin=subprocess.DEVNULL,
                                capture_output=True, timeout=5)
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        self.assertEqual((self.database / "s-ui.db").read_bytes(), self.old_db)

    def test_stopped_disabled_installation_remains_stopped_disabled(self):
        (self.root / "state").write_text("stopped\n")
        (self.root / "enabled").write_text("no\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        self.assertEqual((self.root / "state").read_text(), "stopped\n")
        self.assertEqual((self.root / "enabled").read_text(), "no\n")

    def test_existing_lock_never_stops_or_changes_panel(self):
        Path(str(self.install) + ".update-lock").mkdir()
        result = self.run_install()
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.root / "events").exists())
        self.assertEqual((self.database / "s-ui.db").read_bytes(), self.old_db)

    def test_openrc_uses_same_transaction_and_executable_unit(self):
        (self.root / "unit").unlink()
        result = self.run_install(init="openrc")
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        self.assertIn("new openrc", (self.root / "unit").read_text())
        self.assertEqual((self.root / "unit").stat().st_mode & 0o777, 0o755)

    def test_corrupt_agent_bundle_is_rejected_before_stop(self):
        self.add_bundle()
        (self.package / "agents" / "s-ui-node-linux-amd64").write_bytes(b"corrupt")
        result = self.run_install()
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.root / "events").exists())

    def test_agent_checksums_cannot_point_to_another_file(self):
        self.add_bundle()
        folder = self.package / "agents"
        other = folder / "s-ui-node-linux-amd64.sha256"
        (folder / "s-ui-node-linux-arm64.sha256").write_bytes(other.read_bytes())
        result = self.run_install()
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.root / "events").exists())

    def test_packaged_manifest_failure_prevents_stopping_the_panel(self):
        self.add_bundle()
        result = self.run_install("manifest")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.root / "events").exists())

    def add_bundle(self):
        folder = self.package / "agents"
        folder.mkdir()
        (folder / "manifest.json").write_text("{}")
        for role in ["node", "node-host"]:
            for arch in ["amd64", "arm64"]:
                name = "s-ui-" + role + "-linux-" + arch
                (folder / name).write_bytes(b"agent")
                digest = hashlib.sha256(b"agent").hexdigest()
                (folder / (name + ".sha256")).write_text(digest + "  " + name + "\n")

    def metadata(self, folder, version):
        (folder / "SOURCE.txt").write_text(version + "\n")
        names = ["sui", "s-ui.sh", "s-ui.service", "install-transaction.sh", "SOURCE.txt"]
        names.extend(str(p.relative_to(folder)) for p in (folder / "agents").glob("*"))
        text = "".join(hashlib.sha256((folder / name).read_bytes()).hexdigest() + "  " + name + "\n"
                       for name in sorted(names))
        (folder / "SHA256SUMS").write_text(text)

    def verify_metadata(self, folder, version):
        self.assertEqual((folder / "SOURCE.txt").read_text(), version + "\n")
        result = subprocess.run(["sha256sum", "-c", "SHA256SUMS"], cwd=folder, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr.decode())

    def test_metadata_follows_release_and_snapshot(self):
        self.metadata(self.install, "A")
        self.add_bundle()
        self.metadata(self.package, "B")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        self.verify_metadata(self.install, "B")
        previous, = self.root.glob(".s-ui-backup.*/installation")
        self.verify_metadata(previous, "A")
        self.assertEqual((self.root / "unit").read_text(), "old unit\n")
        self.assertEqual((self.database / "node-key").read_bytes(), b"synthetic-private-key")

    def test_metadata_optional_for_legacy_package(self):
        self.metadata(self.install, "A")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        for name in ("SOURCE.txt", "SHA256SUMS"):
            self.assertFalse((self.install / name).exists())

    def test_invalid_metadata_preserves_installation(self):
        self.metadata(self.install, "A")
        self.metadata(self.package, "B")
        sums = self.package / "SHA256SUMS"
        original = sums.read_bytes()
        for bad in (original[70:], original + b"bad  ../other\n", None):
            if bad is None:
                sums.unlink()
            else:
                sums.write_bytes(bad)
            self.assert_recovered(self.run_install())
            self.verify_metadata(self.install, "A")
        sums.write_bytes(original)
        self.assert_recovered(self.run_install("health"))
        self.verify_metadata(self.install, "A")

    def test_agent_assets_roll_back_together_with_panel(self):
        self.add_bundle()
        (self.install / "agents").mkdir()
        (self.install / "agents" / "previous").write_bytes(b"old agent")
        self.assert_recovered(self.run_install("health"))
        self.assertEqual((self.install / "agents" / "previous").read_bytes(), b"old agent")
        self.assertFalse((self.install / "agents" / "s-ui-node-linux-amd64").exists())

    def test_existing_install_without_intact_database_is_not_a_fresh_install(self):
        path = self.database / "s-ui.db"
        (self.database / "node-key").unlink()
        path.unlink()
        for state in ("missing", "empty"):
            with self.subTest(state=state):
                if state == "empty":
                    path.touch()
                result = self.run_install()
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse((self.root / "events").exists())
                self.assertEqual((self.install / "sui").read_bytes(), self.old_binary)

    def test_fresh_service_cannot_inherit_a_shell_only_database(self):
        shutil.rmtree(self.install)
        for name in ["menu", "unit"]:
            (self.root / name).unlink()
        self.database = self.root / "custom"
        result = self.run_install(external=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.root / "events").exists())
        self.assertFalse(self.database.exists())

    def systemd_environment(self, live_folder, requested, pid="self", configured=""):
        # The process environment is read from /proc at exec time. Change
        # only the caller's shell variable before invoking the resolver.
        script = r'''
source "$HELPER"
init=systemd
unit=/etc/systemd/system/s-ui.service
install_dir=$INSTALL
systemctl() {
    case "$3" in
    --property=MainPID) echo "$LIVE_PID" ;;
    --property=Environment) echo "${STOPPED_ENV:-}" ;;
    --property=EnvironmentFiles) echo "" ;;
    esac
}
[[ $LIVE_PID != self ]] || LIVE_PID=$$
if [[ -n $REQUEST ]]; then export SUI_DB_FOLDER=$REQUEST; else unset SUI_DB_FOLDER; fi
sui_inherit_database || exit 1
printf "%s" "${SUI_DB_FOLDER:-$install_dir/db}"
'''
        env = dict(os.environ, HELPER=str(HELPER), INSTALL=str(self.install),
                   LIVE_PID=pid, REQUEST=str(requested), STOPPED_ENV=configured)
        env.pop("SUI_DB_FOLDER", None)
        if live_folder != self.database:
            env["SUI_DB_FOLDER"] = str(live_folder)
        return subprocess.run(["bash", "-c", script], env=env, capture_output=True, timeout=5)

    def test_service_database_not_overridden_by_callers_environment(self):
        external = self.root / "external"
        external.mkdir()
        for observed, requested in [(external, self.database), (self.database, external)]:
            with self.subTest(observed=observed):
                result = self.systemd_environment(observed, requested)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(b"differs from the service database", result.stderr)

    def test_default_and_live_database_selection(self):
        external = self.root / "external"
        external.mkdir()
        for observed in [self.database, external]:
            for requested in ["", observed]:
                with self.subTest(observed=observed, requested=requested):
                    result = self.systemd_environment(observed, requested)
                    self.assertEqual(result.returncode, 0, result.stderr.decode())
                    self.assertEqual(Path(result.stdout.decode()), observed)

    def test_stopped_service_with_custom_environment_requires_matching_export(self):
        external = self.root / "external"
        external.mkdir()
        configured = f"SUI_DB_FOLDER={external}"
        for requested in ["", self.database, external]:
            with self.subTest(requested=requested):
                result = self.systemd_environment(self.database, requested, "0", configured)
                if requested == external:
                    self.assertEqual(result.returncode, 0, result.stderr.decode())
                    self.assertEqual(Path(result.stdout.decode()), external)
                else:
                    self.assertNotEqual(result.returncode, 0)


    def test_fresh_install_starts_and_enables_service(self):
        self.metadata(self.package, 'B')
        shutil.rmtree(self.install)
        for name in ["menu", "unit"]:
            (self.root / name).unlink()
        (self.root / "state").write_text("stopped\n")
        (self.root / "enabled").write_text("no\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        self.assertEqual((self.root / "state").read_text(), "active\n")
        self.assertEqual((self.root / "enabled").read_text(), "yes\n")
        self.assertEqual((self.root / "unit").read_text(), "new unit\n")

        self.verify_metadata(self.install, 'B')

    def test_fresh_install_failure_retains_failed_data_and_restores_service_state(self):
        shutil.rmtree(self.install)
        for name in ["menu", "unit"]:
            (self.root / name).unlink()
        (self.root / "state").write_text("stopped\n")
        (self.root / "enabled").write_text("no\n")
        result = self.run_install("health")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.install.exists())
        self.assertFalse((self.root / "menu").exists())
        self.assertFalse((self.root / "unit").exists())
        self.assertEqual((self.root / "state").read_text(), "stopped\n")
        self.assertEqual((self.root / "enabled").read_text(), "no\n")
        self.assertEqual(len(list(self.root.glob(".s-ui-backup.*/failed-installation/db/s-ui.db"))), 1)


if __name__ == "__main__":
    unittest.main()
