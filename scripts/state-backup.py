#!/usr/bin/env python3
"""Create or restore a private DB Manager SQLite snapshot, with no spool or secrets."""

import argparse
from contextlib import closing
import os
from pathlib import Path
import shutil
import sqlite3
import stat
import sys
import tempfile

SQLITE_BACKUP = "app.db"


def source_database(state):
    file = state / SQLITE_BACKUP
    info = file.lstat()
    if not stat.S_ISREG(info.st_mode):
        raise ValueError("the state database must be a regular app.db file")
    if info.st_mode & 0o077:
        raise ValueError("the state database must be private (0600)")
    return file


def verify_state(connection):
    if connection.execute("PRAGMA quick_check").fetchall() != [("ok",)]:
        raise ValueError("SQLite quick_check failed")
    if connection.execute("PRAGMA foreign_key_check").fetchone() is not None:
        raise ValueError("SQLite foreign_key_check failed")
    tables = {name for (name,) in connection.execute("SELECT name FROM sqlite_master WHERE type = ?", ("table",))}
    expected = {"schema_migrations", "users", "sessions", "connection_profiles", "connection_grants", "jobs"}
    if not expected <= tables:
        raise ValueError("database does not contain the expected DB Manager tables")


def copy_state(source, destination, revoke_sessions):
    src = source_database(source)
    dest = destination.absolute()
    if not dest.parent.is_dir() or dest.parent.resolve() != dest.parent:
        raise ValueError("destination parent must be an existing canonical path")
    if dest.exists() or dest.is_symlink():
        raise FileExistsError("destination must not exist")

    scratch = Path(tempfile.mkdtemp(prefix="db-manager-state-", dir=dest.parent))
    published = False
    try:
        out = scratch / SQLITE_BACKUP
        out.touch(mode=0o600, exist_ok=False)
        with closing(sqlite3.connect(src.resolve().as_uri() + "?mode=ro", uri=True, timeout=5)) as current:
            with closing(sqlite3.connect(out, timeout=5)) as copy:
                current.backup(copy, pages=128, sleep=.1)
                if revoke_sessions:
                    # A rollback must not reactivate browser sessions present in an older snapshot.
                    copy.execute("DELETE FROM sessions")
                    copy.commit()
                result = copy.execute("PRAGMA journal_mode = DELETE").fetchone()
                if result != ("delete",):
                    raise ValueError("snapshot still uses a WAL sidecar")
                verify_state(copy)

        with out.open("rb") as snapshot:
            os.fsync(snapshot.fileno())

        # Claim the destination without replacing an existing backup or state directory.
        dest.mkdir(mode=0o700)
        try:
            os.link(out, dest / SQLITE_BACKUP)
        except OSError:
            dest.rmdir()
            raise
        published = True
    finally:
        shutil.rmtree(scratch)
    if published:
        print("Private state SQLite snapshot verified and written.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("backup", "restore"))
    parser.add_argument("source", type=Path)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    os.umask(0o077)
    try:
        copy_state(args.source, args.destination, args.command == "restore")
    except (OSError, sqlite3.Error, ValueError) as err:
        print(f"State operation failed: {err}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
