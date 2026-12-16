-- Synthetic disposable fixture schema and least-privilege test accounts
-- for Phase 2+ MySQL 8.4 and MariaDB 11.4 integration testing.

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
  ('ACCT-1002', 'Synthetic Example Two', 'priority', 980.00)
ON DUPLICATE KEY UPDATE display_name = VALUES(display_name);

INSERT INTO orders (customer_id, status, total_cents, notes)
VALUES
  (1, 'paid', 12550, 'Synthetic fixture order'),
  (2, 'pending', 98000, NULL);

INSERT INTO order_items (order_id, line_no, sku, quantity, unit_price_cents)
VALUES
  (1, 1, 'SKU-ALPHA', 2, 6275),
  (2, 1, 'SKU-BETA', 1, 98000)
ON DUPLICATE KEY UPDATE sku = VALUES(sku);

-- Separate least-privilege database identities (never grant SUPER or ALL PRIVILEGES to app users).
CREATE USER IF NOT EXISTS 'dbm_viewer'@'%' IDENTIFIED BY 'dev-only-viewer-pass';
GRANT SELECT, SHOW VIEW ON dbmanager_sandbox.* TO 'dbm_viewer'@'%';

CREATE USER IF NOT EXISTS 'dbm_restricted'@'%' IDENTIFIED BY 'dev-only-restricted-pass';
GRANT SELECT ON dbmanager_sandbox.customers TO 'dbm_restricted'@'%';

CREATE USER IF NOT EXISTS 'dbm_operator'@'%' IDENTIFIED BY 'dev-only-operator-pass';
GRANT SELECT, SHOW VIEW, INSERT, UPDATE, DELETE ON dbmanager_sandbox.* TO 'dbm_operator'@'%';

FLUSH PRIVILEGES;
