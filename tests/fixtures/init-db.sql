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

INSERT INTO customers (account_code, display_name, tier, balance_cents)
VALUES
  ('ACCT-1001', 'Synthetic Example One', 'standard', 125.50),
  ('ACCT-1002', 'Synthetic Example Two', 'priority', 980.00)
ON DUPLICATE KEY UPDATE display_name = VALUES(display_name);

INSERT INTO orders (customer_id, status, total_cents, notes)
VALUES
  (1, 'paid', 12550, 'Synthetic fixture order'),
  (2, 'pending', 98000, NULL);

-- Separate least-privilege database identities (never grant SUPER or ALL PRIVILEGES to app users).
CREATE USER IF NOT EXISTS 'dbm_viewer'@'%' IDENTIFIED BY 'dev-only-viewer-pass';
GRANT SELECT ON dbmanager_sandbox.* TO 'dbm_viewer'@'%';

CREATE USER IF NOT EXISTS 'dbm_operator'@'%' IDENTIFIED BY 'dev-only-operator-pass';
GRANT SELECT, INSERT, UPDATE, DELETE ON dbmanager_sandbox.* TO 'dbm_operator'@'%';

FLUSH PRIVILEGES;
