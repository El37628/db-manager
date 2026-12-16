-- Synthetic disposable fixture schema and least-privilege test accounts
-- for Phase 2+ MySQL 8.4 and MariaDB 11.4 integration testing.

SET NAMES utf8mb4;

CREATE DATABASE IF NOT EXISTS dbmanager_sandbox
  CHARACTER SET utf8mb4
  COLLATE utf8mb4_unicode_ci;

USE dbmanager_sandbox;

CREATE TABLE IF NOT EXISTS customers (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  account_code VARCHAR(32) NOT NULL,
  display_name VARCHAR(120) NOT NULL,
  tier ENUM('standard', 'priority') NOT NULL DEFAULT 'standard',
  balance_cents DECIMAL(12, 2) NOT NULL DEFAULT 0.00,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uq_customers_account_code (account_code)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS orders (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  customer_id BIGINT UNSIGNED NOT NULL,
  status ENUM('pending', 'paid', 'cancelled') NOT NULL DEFAULT 'pending',
  total_cents BIGINT UNSIGNED NOT NULL,
  notes TEXT NULL,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_orders_customer_status (customer_id, status),
  CONSTRAINT fk_orders_customer FOREIGN KEY (customer_id) REFERENCES customers(id)
    ON DELETE RESTRICT ON UPDATE CASCADE
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS order_items (
  order_id BIGINT UNSIGNED NOT NULL,
  line_no INT UNSIGNED NOT NULL,
  sku VARCHAR(48) NOT NULL,
  quantity INT UNSIGNED NOT NULL DEFAULT 1,
  unit_price_cents BIGINT UNSIGNED NOT NULL,
  PRIMARY KEY (order_id, line_no),
  CONSTRAINT fk_order_items_order FOREIGN KEY (order_id) REFERENCES orders(id)
    ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS `audit log 2026` (
  `entry id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `event label` VARCHAR(120) NOT NULL COMMENT 'Synthetic non-ASCII label: café_log',
  `created at` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`entry id`)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS edge_data_types (
  id BIGINT UNSIGNED NOT NULL,
  u64_val BIGINT UNSIGNED NOT NULL,
  amount DECIMAL(24, 8) NOT NULL,
  nullable_note VARCHAR(120) NULL,
  empty_text VARCHAR(64) NOT NULL,
  json_doc JSON NULL,
  bin_payload VARBINARY(255) NULL,
  large_text MEDIUMTEXT NULL,
  `café label` VARCHAR(80) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_edge_nullable_note (nullable_note)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS keyless_events (
  event_code VARCHAR(32) NOT NULL,
  status VARCHAR(24) NOT NULL,
  payload VARCHAR(120) NULL
) ENGINE=InnoDB;

CREATE OR REPLACE VIEW active_customer_orders AS
SELECT
  o.id AS order_id,
  c.account_code,
  c.display_name,
  o.status,
  o.total_cents
FROM orders o
INNER JOIN customers c ON c.id = o.customer_id;

INSERT INTO customers (account_code, display_name, tier, balance_cents)
VALUES
  ('ACCT-1001', 'Synthetic Example One', 'standard', 125.50),
  ('ACCT-1002', 'Synthetic Example Two', 'priority', 980.00),
  ('ACCT-1003', 'Synthetic Example Three', 'standard', 450.25),
  ('ACCT-1004', 'Synthetic Example Four', 'priority', 1200.00)
ON DUPLICATE KEY UPDATE display_name = VALUES(display_name);

INSERT INTO orders (customer_id, status, total_cents, notes)
VALUES
  (1, 'paid', 12550, 'Synthetic fixture order'),
  (2, 'pending', 98000, NULL),
  (1, 'paid', 4200, 'Second paid order'),
  (3, 'cancelled', 1500, NULL);

INSERT INTO order_items (order_id, line_no, sku, quantity, unit_price_cents)
VALUES
  (1, 1, 'SKU-ALPHA', 2, 6275),
  (1, 2, 'SKU-GAMMA', 1, 1200),
  (1, 3, 'SKU-DELTA', 3, 400),
  (2, 1, 'SKU-BETA', 1, 98000),
  (2, 2, 'SKU-EPSILON', 4, 250),
  (3, 1, 'SKU-ZETA', 2, 2100),
  (4, 1, 'SKU-ETA', 1, 1500),
  (4, 2, 'SKU-THETA', 5, 300)
ON DUPLICATE KEY UPDATE sku = VALUES(sku);

INSERT INTO `audit log 2026` (`event label`)
VALUES
  ('synthetic boot check'),
  ('café utf8 entry');

INSERT INTO edge_data_types (
  id, u64_val, amount, nullable_note, empty_text, json_doc, bin_payload, large_text, `café label`
)
VALUES
  (1, 18446744073709551615, 9876543210123456.78901234, NULL, '', '{"k":"v","n":42}', UNHEX('DEADBEEF000102'), REPEAT('A', 6000), 'row-one-alpha'),
  (2, 42, 0.00000001, '100% ready_check', 'non-empty', NULL, NULL, 'short note', 'row-two-beta'),
  (3, 0, -123.45000000, 'bang! and %pct_', '', '[1,2,3]', UNHEX('00FF'), REPEAT('Z', 5200), 'café_match'),
  (4, 9007199254740993, 42.12500000, 'duplicate-tie-check', 'abc', '{"nested":{"ok":true}}', UNHEX('CAFEBABE'), NULL, 'row-four')
ON DUPLICATE KEY UPDATE empty_text = VALUES(empty_text);

INSERT INTO keyless_events (event_code, status, payload)
VALUES
  ('EVT-01', 'ok', 'first'),
  ('EVT-01', 'ok', 'duplicate-row'),
  ('EVT-02', 'warn', NULL),
  ('EVT-03', 'ok', 'third'),
  ('EVT-04', 'err', 'fourth'),
  ('EVT-05', 'ok', 'fifth'),
  ('EVT-06', 'ok', 'sixth'),
  ('EVT-07', 'warn', NULL),
  ('EVT-08', 'ok', 'eighth'),
  ('EVT-09', 'err', 'ninth'),
  ('EVT-10', 'ok', 'tenth'),
  ('EVT-11', 'ok', 'eleventh');

-- Separate least-privilege database identities (never grant SUPER or ALL PRIVILEGES to app users).
CREATE USER IF NOT EXISTS 'dbm_viewer'@'%' IDENTIFIED BY 'dev-only-viewer-pass';
GRANT SELECT, SHOW VIEW ON dbmanager_sandbox.* TO 'dbm_viewer'@'%';

CREATE USER IF NOT EXISTS 'dbm_restricted'@'%' IDENTIFIED BY 'dev-only-restricted-pass';
GRANT SELECT ON dbmanager_sandbox.customers TO 'dbm_restricted'@'%';

CREATE USER IF NOT EXISTS 'dbm_operator'@'%' IDENTIFIED BY 'dev-only-operator-pass';
GRANT SELECT, SHOW VIEW, INSERT, UPDATE, DELETE ON dbmanager_sandbox.* TO 'dbm_operator'@'%';

CREATE USER IF NOT EXISTS 'dbm_ddl_admin'@'%' IDENTIFIED BY 'dev-only-ddl-pass';
GRANT SELECT, SHOW VIEW, INSERT, UPDATE, DELETE, CREATE, ALTER, DROP, INDEX, REFERENCES ON dbmanager_sandbox.* TO 'dbm_ddl_admin'@'%';

FLUSH PRIVILEGES;
