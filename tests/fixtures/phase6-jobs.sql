-- Synthetic fixture administration for the disposable Phase 6 Compose project.
CREATE USER 'dbm_transfer_fixture'@'%' IDENTIFIED BY 'dev-only-transfer-fixture-pass';
GRANT SELECT, INSERT, CREATE, DROP, LOCK TABLES ON dbmanager_sandbox.* TO 'dbm_transfer_fixture'@'%';
