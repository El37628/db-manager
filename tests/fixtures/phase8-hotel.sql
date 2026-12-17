-- Disposable hotel schema projected from the legacy Django data model.
-- All rows and names are synthetic. This fixture contains no hotel exports.
SET NAMES utf8mb4;

USE dbmanager_sandbox;

CREATE TABLE phase8_fixture_identity (
  label VARCHAR(80) NOT NULL PRIMARY KEY
) ENGINE=InnoDB;
INSERT INTO phase8_fixture_identity VALUES ('dbmanager-phase8-synthetic-hotel-fixture-v1');
CREATE TABLE phase8_room (
  id BIGINT NOT NULL PRIMARY KEY,
  hotel_id BIGINT NOT NULL,
  number VARCHAR(10) NOT NULL,
  is_available BOOLEAN NOT NULL,
  is_display BOOLEAN NOT NULL,
  size DECIMAL(5,2) DEFAULT NULL,
  UNIQUE KEY room_number_hotel (number, hotel_id),
  KEY room_hotel_display_no (hotel_id, is_display, number)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE phase8_reservation (
  id BIGINT NOT NULL PRIMARY KEY,
  hotel_id BIGINT NOT NULL,
  reservation_number VARCHAR(32) NOT NULL,
  arrival DATE,
  departure DATE,
  rate_overrides JSON NOT NULL,
  rate_amount DECIMAL(10,2),
  deposit_paid DECIMAL(10,2) NOT NULL DEFAULT 0,
  comments TEXT,
  UNIQUE KEY reservation_hotel_number (hotel_id, reservation_number)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE phase8_checkin (
  id BIGINT NOT NULL PRIMARY KEY,
  room_id BIGINT,
  reservation_id BIGINT,
  arrival DATETIME(6),
  departure DATETIME(6),
  is_checked_out BOOLEAN NOT NULL DEFAULT FALSE,
  CONSTRAINT phase8_ci_room FOREIGN KEY (room_id) REFERENCES phase8_room(id),
  CONSTRAINT phase8_ci_res FOREIGN KEY (reservation_id) REFERENCES phase8_reservation(id),
  KEY ci_room_arrival_departure (room_id, arrival, departure),
  KEY ci_out_dep (is_checked_out, departure)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
INSERT INTO phase8_room VALUES (1,1,'A-01',FALSE,TRUE,18.50),(2,1,'A-02',TRUE,TRUE,NULL);
INSERT INTO phase8_reservation VALUES
  (1,1,'SYNTHETIC-0001','2026-12-01','2026-12-02','{"by_room":{"1":{"rate_amount":"115.50"}}}',115.50,9.99,'Synthetic guest booking'),
  (2,1,'SYNTHETIC-0002','2026-12-03','2026-12-05','{}',NULL,0.00,NULL);
INSERT INTO phase8_checkin VALUES (1,1,1,'2026-12-01 14:00:00.123456','2026-12-02 11:00:00.000000',FALSE);
