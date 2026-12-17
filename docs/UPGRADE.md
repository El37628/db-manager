# Upgrade and recover application state

A DB Manager state snapshot contains users, roles, encrypted connection profiles and audit records. Export and import files belong to the transfer spool. MySQL and MariaDB data requires a separate backup from the database owner.

## Before an upgrade

1. Stop incoming traffic and wait for active transfers and pinned transactions to finish. Stop the DB Manager process.
2. Snapshot the mounted state directory's SQLite database into a new private directory. This command uses SQLite's backup API and verifies database integrity.

   ```bash
   python3 scripts/state-backup.py backup /path/to/current-state /path/to/private-backup
   ```
3. Keep the snapshot, previous OCI digest, and the matching master key in separate controlled storage. Also retain the CA certificates referenced by connection profiles. Store no master key, spool files, or database password in the snapshot directory.
4. Restore into a new private volume and use that volume for the candidate. Run with read-only target accounts, verify readiness, sign in, and test each connection. After accepting the upgrade, direct traffic to the candidate.

## Restore or roll back

```bash
python3 scripts/state-backup.py restore /path/to/private-backup /path/to/new-state
```

Restore uses a new directory and revokes every restored session. Reattach the separately backed-up CA certificates beneath its `certs/` directory. Ensure user 10001 can read the master key file and owns the restored state volume. Start the prior image with the snapshot taken before its upgrade. Keep the upgraded volume intact for diagnosis. SQLite migration changes and changes to target databases have independent rollback procedures. Use the target database's backup and restore process for any target changes.

The snapshot omits private transfer artifacts. Queued and running jobs are interrupted on restart. Completed download records whose files are absent become unavailable. The workspace keeps confirmed write counts where those counts already reached state storage.

## Rotate or recover credentials

For routine credential rotation, issue new passwords at the database, update the read and optional write identities in each authorized profile, test the connections, then revoke the old database passwords. Keep the application offline if changing its master key. Restore the pre-change snapshot and its matching key when recovering from a failed rotation. If the master key is lost, re-enter each target credential using an approved replacement key. Keep the mounted secret outside the app volume and protect it from CI, container logs and source control.
