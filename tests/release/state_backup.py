from contextlib import closing
from pathlib import Path
import sqlite3
import stat
import subprocess
import sys
import tempfile


ROOT = Path(__file__).resolve().parents[2]


def invoke(action, source, destination, *, expected=0):
    result = subprocess.run(
        [sys.executable, str(ROOT / "scripts/state-backup.py"), action, str(source), str(destination)],
        capture_output=True, text=True,
    )
    assert result.returncode == expected, (result.stdout, result.stderr)


def inspect(directory, expected_sessions):
    assert stat.S_IMODE(directory.stat().st_mode) == 0o700
    assert list(directory.iterdir()) == [directory / "app.db"]
    db = directory / "app.db"
    assert stat.S_IMODE(db.stat().st_mode) == 0o600
    with closing(sqlite3.connect(db)) as conn:
        assert conn.execute("SELECT COUNT(*) FROM sessions").fetchone() == (expected_sessions,)
        assert conn.execute("SELECT username FROM users").fetchall() == [("local-admin",)]
        assert conn.execute("SELECT COUNT(*) FROM schema_migrations").fetchone() == (4,)
        assert conn.execute("PRAGMA foreign_key_check").fetchall() == []


with tempfile.TemporaryDirectory(prefix="db-manager-test-restore-") as temp:
    state, backup, restored = (Path(temp) / name for name in ("state", "backup", "restored"))
    state.mkdir(mode=0o700)
    (state / "spool").mkdir()
    (state / "spool" / "export.csv").write_text("synthetic,fixture\n", encoding="utf-8")
    (state / "app.db").touch(mode=0o600)
    with closing(sqlite3.connect(state / "app.db")) as live:
        assert live.execute("PRAGMA journal_mode = WAL").fetchone() == ("wal",)
        live.execute("PRAGMA foreign_keys = ON")
        live.execute("CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT, applied_at TEXT)")
        for file in sorted((ROOT / "migrations").glob("[0-9]*.sql")):
            live.executescript(file.read_text(encoding="utf-8"))
            live.execute("INSERT INTO schema_migrations VALUES (?, ?, ?)", (int(file.name[:4]), file.name, "2026-01-01"))
        live.execute(
            "INSERT INTO users (id, username, display_name, role, password_hash, is_active, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
            ("local-admin", "local-admin", "Local Admin", "admin", "fixture-hash", 1, "2026-01-01", "2026-01-01"),
        )
        live.execute(
            "INSERT INTO sessions (id, user_id, token_hash, csrf_token_hash, ip_address, user_agent, expires_at, last_seen_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
            ("session", "local-admin", "fixture-token-hash", "fixture-csrf-hash", "127.0.0.1", "fixture", "2026-01-02", "2026-01-01", "2026-01-01"),
        )
        live.commit()
        assert (state / "app.db-wal").stat().st_size > 0
        invoke("backup", state, backup)
        invoke("backup", state, backup, expected=1)
        invoke("restore", backup, restored)
        inspect(backup, expected_sessions=1)
        inspect(restored, expected_sessions=0)
        assert live.execute("SELECT COUNT(*) FROM sessions").fetchone() == (1,)
print("WAL backup, recovery, permissions, session revocation and spool exclusion verified")
