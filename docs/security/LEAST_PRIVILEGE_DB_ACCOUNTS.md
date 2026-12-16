# Provisioning Least-Privilege MySQL & MariaDB Accounts

DB Manager relies on **actual database server grants** as the authoritative read/write boundary rather than SQL string parsing alone. Never configure `root`, `ALL PRIVILEGES`, `SUPER`, or `GRANT OPTION` accounts inside DB Manager connection profiles.

---

## 1. Read-Only Viewer Profile Account

Use this account for day-to-day schema discovery, table browsing, and read-only SQL inspection (Phases 2–4). Restrict the client host (`'10.20.0.%'` or your private app subnet) and enforce TLS (`REQUIRE X509` or `REQUIRE SSL`).

### MySQL 8.0 / 8.4

```sql
CREATE USER 'dbm_readonly'@'10.20.0.%'
  IDENTIFIED BY '<strong-random-password>'
  REQUIRE SSL;

GRANT SELECT, SHOW VIEW ON app_production.* TO 'dbm_readonly'@'10.20.0.%';
```

### MariaDB 10.11 / 11.4

```sql
CREATE USER 'dbm_readonly'@'10.20.0.%'
  IDENTIFIED BY '<strong-random-password>'
  REQUIRE SSL;

GRANT SELECT, SHOW VIEW ON app_production.* TO 'dbm_readonly'@'10.20.0.%';
```

> **Note:** `information_schema` visibility automatically tracks the databases and tables granted to `'dbm_readonly'`. Schemas and tables without grants remain hidden from the Schema Explorer.

---

## 2. Scoped Operator Account (Phase 5+ Write Profiles Only)

Keep write-capable profiles separate from read-only profiles so viewer roles and routine browsing never use write credentials.

```sql
CREATE USER 'dbm_operator'@'10.20.0.%'
  IDENTIFIED BY '<distinct-strong-random-password>'
  REQUIRE SSL;

GRANT SELECT, SHOW VIEW, INSERT, UPDATE, DELETE
  ON app_staging.* TO 'dbm_operator'@'10.20.0.%';
```

Only grant `CREATE`, `ALTER`, `INDEX`, or `DROP` to a separate administrative migration profile when schema operations are explicitly required on non-production or approved maintenance targets.

---

## 3. Verifying Grants

Inspect granted privileges before registering the profile in DB Manager:

```sql
SHOW GRANTS FOR 'dbm_readonly'@'10.20.0.%';
```

Ensure neither `ALL PRIVILEGES` nor `GRANT OPTION` appears in the output.
