# Deploy a DB Manager release candidate

Use a tested image digest and a private application state volume. The Compose example publishes the HTTP origin on host loopback. Put it behind an HTTPS reverse proxy or a Cloudflare Tunnel with an Access policy. Keep the DB Manager sign-in active, including when the proxy already authenticates users.

1. Save the [Compose example](../deployment/compose.production.yaml) and [environment example](../deployment/app.env.example) outside source control. Set the image to a tested digest, the full HTTPS public URL, and exact outbound DB hosts, CIDRs and ports. Allow TLS by verified server hostname.
2. Generate a 32-byte master key and a separate high-entropy first-run secret. Mount them through the Compose secret entries. The container runs as UID and GID 10001. Ensure the mapped app user can read the secrets and write its private state volume.
3. Create the dedicated external Docker network. Attach only the intended database services or routes. The Compose file publishes an app port on `127.0.0.1` and publishes no target DB ports. Enforce corresponding egress rules outside DB Manager.
4. Verify the TLS proxy configuration and trust only the actual forwarding proxy. Start with SELECT-only credentials. Use separate least-privilege database identities for approved writes. Keep production write mode disabled until the independent review and targeted acceptance checks have passed.
5. Open the HTTPS URL and create the administrator with the bootstrap secret. Once setup is recorded, remove the bootstrap secret from both the container configuration and the secret mount. Keep the master key mounted.

For host-based proxy deployment, forward your hostname to `http://127.0.0.1:8080`. The Caddy example uses that origin. A host-based cloudflared instance uses the same loopback origin. For containerized proxies, create a private ingress network and replace the host-port mapping with an internal route; do not port-forward the target DB. Overwrite untrusted forwarded headers and use `APP_TRUSTED_PROXIES` only for narrowly scoped forwarding addresses.

The release candidate bundles Go and frontend assets in one image. Docker state uses a writable private volume and the root filesystem is read-only. Preserve enough disk for configured job artifacts and SQLite. Log rotation follows the [operational limits](performance/OPERATIONS.md).

## Preconfigure connections to Compose databases

For databases in the same Compose project, you can provision read-only connection profiles on startup. Use the actual Compose service names as the profile hosts. In this example, the existing services are `db` and `reports_db`. Attach both to the existing `db-admin` network, include their names in `APP_ALLOWED_DB_HOSTS` in `app.env`, and allow their internal TCP ports through the configured port and network rules. The database services can keep their ports private to Docker.

Merge these entries into the existing Compose file. Keep the current master-key and bootstrap configuration. The short `depends_on` list starts the database services before DB Manager. Use `condition: service_healthy` with a database healthcheck if startup must wait for database readiness.

```yaml
services:
  db-manager:
    depends_on:
      - db
      - reports_db
    environment:
      APP_CONNECTION_PROFILES_FILE: /run/secrets/db_manager_connections
    secrets:
      - db_manager_key
      - db_manager_bootstrap
      - db_manager_connections
      - db_manager_reader_password
      - reports_reader_password

secrets:
  db_manager_connections:
    file: ./secrets/profiles.json
  db_manager_reader_password:
    file: ./secrets/db-manager-reader-password
  reports_reader_password:
    file: ./secrets/reports-reader-password
```

Save `profiles.json` and the separate password files outside source control. For each password, set `password_file` to the name it will have under `/run/secrets`. Ensure the file-backed mounts are readable by container UID 10001. Create the target accounts in their databases with SELECT-only access to the required schemas.

```json
[
  {
    "name": "Application data",
    "host": "db",
    "default_database": "application",
    "username": "app_reader",
    "password_file": "db_manager_reader_password"
  },
  {
    "name": "Reports",
    "dialect": "mariadb",
    "host": "reports_db",
    "port": 3306,
    "default_database": "reports",
    "username": "reports_reader",
    "password_file": "reports_reader_password",
    "tls_mode": "verify_full",
    "ssl_ca_path": "reports-ca.pem"
  }
]
```

The defaults are `mysql`, port `3306` and `verify_full`. The default database is optional. With `verify_full`, the server certificate must cover the configured Compose hostname. For a private CA, place the CA certificate under `/data/certs` and set `ssl_ca_path` relative to that directory. For a disposable nonproduction database without trusted certificates, you can set `tls_mode` to `preferred`, which permits an unencrypted connection.

At startup, DB Manager checks the network policy and resolves the host for each new profile. A provisioning error stops startup before any of the new profiles are saved. The database login happens when you use the profile. The administrator still signs in normally and must grant access to other users through the app.

DB Manager matches existing profiles by exact name and inserts missing profiles together in one transaction. Update existing profiles and rotate saved credentials in **Connections**. If you delete a profile from the UI while it is still listed in the manifest, the next restart creates it again.

## Sign in with database accounts

Choose `APP_AUTH_MODE=database` if each person should sign in directly to an approved MySQL or MariaDB server. The sign-in form lists the configured servers. You select a server and enter a username and password for that database. This mode uses database accounts in place of managed DB Manager users and first-run administrator setup.

Each login has its own session and uses the supplied database account for reads and writes. MySQL and MariaDB grants determine what that account can do. A server entry with `read_only: true` disables writes through DB Manager even when the account has write grants. In production mode, the application's production write policy also applies. Database credentials stay in memory for the session. Signing out or letting the session expire revokes access. Sign in again after DB Manager restarts.

### Publish the app on a trusted LAN

Merge the fragment below into your existing Compose file. Replace the DB Manager port mapping with your host's LAN IP and the port you want browsers to use. Keep your database service definitions and attach them to the same network as DB Manager. The example assumes both database services listen on port `3306` inside Docker. [Compose networking](https://docs.docker.com/compose/how-tos/networking/) · [Docker port publishing](https://docs.docker.com/engine/network/port-publishing/)

This configuration serves plain HTTP. Your database username and password travel unencrypted between your browser and DB Manager, even when DB Manager verifies TLS to the database. Restrict the published port to clients on the intended LAN using the host firewall.

Keep the master key mount. Remove `APP_BOOTSTRAP_SECRET_FILE`, the corresponding bootstrap secret mount, and any managed connection profile provisioning configuration from this service and its environment file.

```yaml
services:
  db-manager:
    depends_on:
      - db
      - reports_db
    ports:
      - "192.0.2.25:56002:8080"
    environment:
      APP_LISTEN_ADDR: "0.0.0.0:8080"
      APP_PUBLIC_URL: "http://192.0.2.25:56002"
      APP_PRODUCTION: "false"
      APP_SECURE_COOKIES: "false"
      APP_AUTH_MODE: database
      APP_DATABASE_SERVERS_FILE: /run/secrets/db_manager_servers
      APP_MASTER_KEY_FILE: /run/secrets/db_manager_key
      APP_ALLOWED_DB_HOSTS: "db,reports_db"
      APP_ALLOWED_DB_PORTS: "3306"
    secrets:
      - db_manager_key
      - db_manager_servers
    networks:
      - db-admin
  db:
    networks:
      - db-admin
  reports_db:
    networks:
      - db-admin

secrets:
  db_manager_servers:
    file: ./secrets/servers.json
```

Save this example as `./secrets/servers.json`. The file lists server addresses and connection policy. Users supply the database username and password at sign-in.

```json
[
  {
    "name": "Application data",
    "host": "db"
  },
  {
    "name": "Reports",
    "dialect": "mariadb",
    "host": "reports_db",
    "port": 3306,
    "tls_mode": "verify_full",
    "ssl_ca_path": "reports-ca.pem",
    "read_only": true
  }
]
```

Each entry requires a name and host. The defaults are `mysql`, port `3306`, `verify_full` TLS and `read_only: false`. With `verify_full`, each server certificate must cover the configured hostname. For a private CA, put the CA file under `/data/certs` and set the optional `ssl_ca_path` relative to that directory. Ensure container UID 10001 can read the server list and CA files.

Use the TLS mode that already works for each target. If your current internal connection uses `preferred`, specify it on that server entry. This mode is available when `APP_PRODUCTION=false` and can fall back to an unencrypted database connection.

Open the URL for the host and port from your mapping. Select **Application data** or **Reports** and sign in with a database account that has the grants you need.

[Cloudflare Tunnel documentation](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/) · [State backup and upgrades](UPGRADE.md)
