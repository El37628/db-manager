# Release candidate checks

Run `scripts/phase8-gate.sh` with Docker, Go, Node, Python with Playwright and PyYAML, and Chromium. It provisions disposable loopback database fixtures. The OCI package command builds `linux/amd64` and `linux/arm64` locally and validates both image manifests, content digests, SBOMs and provenance attestations. Hardware or registered QEMU emulation must support both architectures. The smoke tests and vulnerability scans use the same config and layers as the candidate archive. The gate fails on high or critical image findings and retains scan evidence. CI runs this through a manually dispatched read-only workflow. The workflow produces artifacts without a registry push.

Set `PHASE8_ARTIFACT_DIR` outside the tracked worktree. `DB_MANAGER_RELEASE_VERSION` defaults to `1.0.0-rc.1`. The candidate includes the version in the service binary and the OCI labels, along with the Git revision. Builds from a worktree with pending changes carry a `-dirty` revision suffix.

Use `sha256sum -c SHA256SUMS` to verify the archive and recorded evidence. A release manager can supply an offline Ed25519 private key via `PHASE8_SIGNING_KEY_FILE`. Verify a checksum signature with a separately trusted public key.

```bash
openssl pkeyutl -verify -rawin -pubin -inkey release-public.pem \
  -in SHA256SUMS -sigfile SHA256SUMS.sig
```

## Release notes and licenses

Summarize user-facing changes and known constraints in the candidate notes. Include the supported database versions, architecture checks, state migration and rollback instructions, and scan and acceptance results. Base the notes on the checked-out revision and the recorded phase evidence.

The application uses Apache-2.0. Bundled components retain their own license terms. Review the Go and frontend dependency inventories, Alpine component SBOM and applicable notices when distributing an image.

## Database compatibility

The local release gate exercises these disposable database versions.

| Database | Fixture patch | Upstream maintenance |
|---|---|---|
| MySQL | 8.4.9 | 8.4 LTS |
| MySQL | 8.0.46 | Legacy compatibility. MySQL 8.0 reached end of life in April 2026. |
| MariaDB | 11.4.14 | Community maintenance through May 2029 |
| MariaDB | 10.11.20 | Community maintenance through February 2028 |

[MySQL 8.4 release notes](https://dev.mysql.com/doc/relnotes/mysql/8.4/en/) · [MySQL 8.0 release notes](https://dev.mysql.com/doc/relnotes/mysql/8.0/en/) · [MariaDB maintenance policy](https://mariadb.org/about/#maintenance-policy)

## Acceptance

- Record versions and image digests for both architectures.
- Verify health and readiness, backup and upgrade on disposable state, and persistence after shutdown.
- Verify session, proxy, CSRF, connection, job and write boundaries on the supported database versions.
- Test the candidate against the representative hotel schema. Start with SELECT-only credentials and use a separately approved disposable copy for write testing.
- Keep production read-only until an independent security review and deployment owner sign-off have been recorded.
- Obtain separate approval before publishing the candidate or opening production access.

[Docker build attestations](https://docs.docker.com/build/metadata/attestations/) · [Trivy image scanning](https://trivy.dev/latest/docs/target/container_image/)
