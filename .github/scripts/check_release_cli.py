"""Run the Linux release executable against a disposable SQLite database."""
import os
from pathlib import Path
import sqlite3
import subprocess
from tempfile import TemporaryDirectory


def check_release(binary: Path, version: str):
    with TemporaryDirectory() as folder:
        def run(command):
            return subprocess.run(
                [binary, command], cwd=folder, check=True, timeout=60,
                env={"SUI_DB_FOLDER": folder, "HOME": folder, "PATH": os.defpath},
                stdout=subprocess.PIPE, text=True,
            ).stdout

        if version not in run("-v"):
            raise RuntimeError("Unexpected panel version")
        run("verify-agents")
        path = Path(folder) / "s-ui.db"
        run("migrate")
        if path.exists():
            raise RuntimeError("Migration created a database before first start")
        with sqlite3.connect(path) as db:
            db.executescript("""
                CREATE TABLE settings (key TEXT, value TEXT);
                INSERT INTO settings VALUES ('version', '1.6.8'), ('webPath', '/fixture/');
                CREATE TABLE clients (id INTEGER PRIMARY KEY, name TEXT, up INTEGER, down INTEGER);
                INSERT INTO clients VALUES (1, 'fixture', 25, 50);
            """)
        db.close()
        for _ in range(2):
            run("migrate")
            with sqlite3.connect(path) as db:
                settings = dict(db.execute("SELECT key, value FROM settings"))
                clients = db.execute("SELECT name, up, down FROM clients").fetchall()
            db.close()
            if settings.get("version") != version or settings.get("webPath") != "/fixture/":
                raise RuntimeError("Migration did not retain panel settings")
            if clients != [("fixture", 25, 50)]:
                raise RuntimeError("Migration changed client counters")


if __name__ == "__main__":
    check_release(Path("s-ui/sui").resolve(), Path("config/version").read_text().strip())
