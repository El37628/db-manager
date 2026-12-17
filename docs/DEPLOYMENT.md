# Deploy a DB Manager release candidate

Use a tested image digest and a private application state volume. The Compose example publishes the HTTP origin on host loopback. Put it behind an HTTPS reverse proxy or a Cloudflare Tunnel with an Access policy. Keep the DB Manager sign-in active, including when the proxy already authenticates users.

1. Save the [Compose example](../deployment/compose.production.yaml) and [environment example](../deployment/app.env.example) outside source control. Set the image to a tested digest, the full HTTPS public URL, and exact outbound DB hosts, CIDRs and ports. Allow TLS by verified server hostname.
2. Generate a 32-byte master key and a separate high-entropy first-run secret. Mount them through the Compose secret entries. The container runs as UID and GID 10001. Ensure the mapped app user can read the secrets and write its private state volume.
3. Create the dedicated external Docker network. Attach only the intended database services or routes. The Compose file publishes an app port on `127.0.0.1` and publishes no target DB ports. Enforce corresponding egress rules outside DB Manager.
4. Verify the TLS proxy configuration and trust only the actual forwarding proxy. Start with SELECT-only credentials. Use separate least-privilege database identities for approved writes. Keep production write mode disabled until the independent review and targeted acceptance checks have passed.
5. Open the HTTPS URL and create the administrator with the bootstrap secret. Once setup is recorded, remove the bootstrap secret from both the container configuration and the secret mount. Keep the master key mounted.

For host-based proxy deployment, forward your hostname to `http://127.0.0.1:8080`. The Caddy example uses that origin. A host-based cloudflared instance uses the same loopback origin. For containerized proxies, create a private ingress network and replace the host-port mapping with an internal route; do not port-forward the target DB. Overwrite untrusted forwarded headers and use `APP_TRUSTED_PROXIES` only for narrowly scoped forwarding addresses.

The release candidate bundles Go and frontend assets in one image. Docker state uses a writable private volume and the root filesystem is read-only. Preserve enough disk for configured job artifacts and SQLite. Log rotation follows the [operational limits](performance/OPERATIONS.md).

[Cloudflare Tunnel documentation](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/) · [State backup and upgrades](UPGRADE.md)
