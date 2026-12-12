-- MySQL dump 10.13  Distrib 8.0.36, for Win64 (x86_64)
--
-- Host: localhost    Database: hotel_hms
-- ------------------------------------------------------
/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;
/*!40101 SET NAMES utf8mb4 */;
/*!40014 SET @OLD_FOREIGN_KEY_CHECKS=@@FOREIGN_KEY_CHECKS, FOREIGN_KEY_CHECKS=0 */;

DROP TABLE IF EXISTS `room_types`;
CREATE TABLE `room_types` (
  `id` int NOT NULL AUTO_INCREMENT,
  `name` varchar(100) NOT NULL,
  `slug` varchar(100) DEFAULT NULL,
  `description` text,
  `base_price` decimal(12,2) NOT NULL DEFAULT '0.00',
  `max_occupancy` int DEFAULT '2',
  `extra_bed_price` decimal(12,2) DEFAULT NULL,
  `amenities` json DEFAULT NULL,
  `created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  UNIQUE KEY `slug` (`slug`)
) ENGINE=InnoDB AUTO_INCREMENT=4 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

LOCK TABLES `room_types` WRITE;
/*!40000 ALTER TABLE `room_types` DISABLE KEYS */;
INSERT INTO `room_types` VALUES (1,'Standard','standard','Queen bed, AC; Wi-Fi (fast)',25000.00,2,5000.00,'[\"tv\",\"ac\"]','2025-01-10 09:00:00'),(2,'Deluxe','deluxe','King bed\nCity view',40000.50,2,NULL,NULL,'2025-01-10 09:00:00'),(3,'Executive Suite','suite',NULL,65000.00,3,NULL,NULL,'2025-01-10 09:00:00');
/*!40000 ALTER TABLE `room_types` ENABLE KEYS */;
UNLOCK TABLES;

CREATE TABLE `rooms` (
  `id` int NOT NULL AUTO_INCREMENT,
  `room_type_id` int NOT NULL,
  `room_number` varchar(20) NOT NULL,
  `floor` int DEFAULT NULL,
  `status` enum('available','occupied','dirty','maintenance','reserved') DEFAULT 'available',
  `notes` text,
  PRIMARY KEY (`id`),
  KEY `fk_rt` (`room_type_id`),
  CONSTRAINT `fk_rt` FOREIGN KEY (`room_type_id`) REFERENCES `room_types` (`id`)
) ENGINE=InnoDB;
INSERT INTO `rooms` VALUES (1,1,'101',1,'occupied',NULL),(2,1,'102',1,'dirty','Bathroom tap; needs fixing'),(3,2,'201',2,'available',NULL),(4,2,'202',2,'maintenance','AC leaking'),(5,3,'301',3,'reserved',NULL),(6,9,'999',9,'available','orphan room');

CREATE TABLE `guests` (`id` int NOT NULL AUTO_INCREMENT, `first_name` varchar(80), `last_name` varchar(80), `email` varchar(150), `phone` varchar(30), `nationality` varchar(60), `address` text, `id_type` varchar(30), `id_number` varchar(40), PRIMARY KEY (`id`));
INSERT INTO `guests` VALUES (1,'Chidi \"CJ\"','Okafor','chidi@example.com','+2348031234567','Nigerian','12 Allen Avenue,\n Ikeja, Lagos','national_id','12345678901'),(2,'Siobhan','O\'Brien',NULL,'+447700900123','Irish',NULL,'international passport','pa1234567'),(3,'Amina','Bello','','+2348059876543',NULL,NULL,NULL,NULL);

CREATE TABLE `bookings` (
  `id` int NOT NULL AUTO_INCREMENT,
  `booking_ref` varchar(20) NOT NULL,
  `guest_id` int DEFAULT NULL,
  `room_id` int DEFAULT NULL,
  `room_type_id` int DEFAULT NULL,
  `check_in` date NOT NULL,
  `check_out` date NOT NULL,
  `status` enum('pending','confirmed','checked_in','checked_out','cancelled','no_show') DEFAULT 'pending',
  `source` varchar(30) DEFAULT 'walk_in',
  `room_rate` decimal(12,2) DEFAULT NULL,
  `total_amount` decimal(12,2) DEFAULT '0.00',
  `paid_amount` decimal(12,2) DEFAULT '0.00',
  `special_requests` text,
  `adults` int DEFAULT '1',
  `children` int DEFAULT '0',
  `purpose_of_visit` varchar(120) DEFAULT NULL,
  `id_type` varchar(30) DEFAULT NULL,
  `id_number` varchar(40) DEFAULT NULL,
  `created_at` datetime DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`)
);
INSERT INTO `bookings` (`id`,`booking_ref`,`guest_id`,`room_id`,`room_type_id`,`check_in`,`check_out`,`status`,`source`,`room_rate`,`total_amount`,`paid_amount`,`special_requests`,`adults`,`children`,`purpose_of_visit`,`id_type`,`id_number`,`created_at`) VALUES
(10,'BK-1A2B3C4D',1,1,1,'2026-12-10','2026-12-14','checked_in','walk_in',25000.00,100000.00,60000.00,'Late check-out, please',2,1,'Business',NULL,NULL,'2026-12-10 13:05:00'),
(11,'BK-5E6F7A8B',2,5,3,'2026-12-20','2026-12-23','confirmed','website',65000.00,195000.00,0.00,NULL,1,0,'Holiday',NULL,NULL,'2026-12-01 08:30:00'),
(12,'BK-9C0D1E2F',3,3,2,'2026-11-02','2026-11-04','checked_out','walk_in',40000.00,80000.00,80000.00,NULL,1,0,'Wedding','drivers licence','lag-123-ab','2026-11-02 12:00:00'),
(13,'BK-DUPLICATE',1,NULL,1,'2026-12-24','2026-12-25','pending','phone',25000.00,25000.00,0.00,NULL,1,0,NULL,NULL,NULL,'2026-12-05 10:00:00'),
(14,'BK-9C0D1E2F',99,2,1,'2026-12-28','2026-12-28','reserved','phone',25000.00,25000.00,0.00,NULL,1,0,NULL,NULL,NULL,'2026-12-06 10:00:00');

CREATE TABLE `payments` (`id` int NOT NULL AUTO_INCREMENT, `booking_id` int, `folio_id` int, `guest_id` int, `pos_order_id` int, `amount` decimal(12,2), `currency` varchar(3), `method` varchar(30), `status` varchar(20), `reference` varchar(100), `notes` text, `received_by` int, `created_at` datetime, PRIMARY KEY (`id`));
INSERT INTO `payments` VALUES (1,10,1,1,NULL,50000.00,'NGN','cash','completed',NULL,NULL,2,'2026-12-10 13:10:00'),(2,10,1,1,NULL,10000.00,'NGN','bank_transfer','completed','TRF-778',NULL,2,'2026-12-11 09:00:00'),(3,12,2,3,NULL,80000.00,'NGN','card','completed','POS-1192',NULL,2,'2026-11-02 12:05:00'),(4,11,NULL,2,NULL,195000.00,'NGN','paystack','pending','PSK-x',NULL,NULL,'2026-12-01 08:31:00'),(5,NULL,NULL,NULL,77,4500.00,'NGN','cash','completed',NULL,NULL,4,'2026-12-11 20:00:00');

CREATE TABLE `folio_items` (`id` int NOT NULL AUTO_INCREMENT, `folio_id` int, `booking_id` int, `guest_id` int, `source_type` varchar(30), `source_id` int, `description` varchar(255), `quantity` int, `unit_price` decimal(12,2), `amount` decimal(12,2), `debit_credit` enum('debit','credit'), `posted_by` int, `notes` text, `created_at` datetime, PRIMARY KEY (`id`));
INSERT INTO `folio_items` VALUES (1,1,10,1,'room',NULL,'Room charge 4 nights',4,25000.00,100000.00,'debit',2,NULL,'2026-12-10 13:05:00'),(2,1,10,1,'pos',77,'Bar: 3x Star, 1x Suya',1,7500.00,7500.00,'debit',4,NULL,'2026-12-10 21:00:00'),(3,1,10,1,'laundry',NULL,'Laundry (3 items)',3,1500.00,4500.00,'debit',2,NULL,'2026-12-11 10:00:00'),(4,1,10,1,'discount',NULL,'Loyal guest discount',1,2000.00,2000.00,'credit',1,NULL,'2026-12-11 10:05:00'),(5,1,10,1,'payment',1,'Cash payment',1,50000.00,50000.00,'credit',2,NULL,'2026-12-10 13:10:00');

CREATE TABLE `inventory_items` (`id` int NOT NULL AUTO_INCREMENT, `category_id` int, `name` varchar(120), `sku` varchar(40), `unit` varchar(20), `quantity` decimal(12,3), `min_quantity` decimal(12,3), `cost_per_unit` decimal(12,2), `supplier` varchar(120), `is_active` tinyint(1) DEFAULT '1', PRIMARY KEY (`id`));
INSERT INTO `inventory_items` VALUES (1,1,'Star lager','STAR','bottle',47.000,24.000,700.00,'Nigerian Breweries',1),(2,2,'Rice','RICE','kg',12.500,10.000,1200.00,NULL,1),(3,1,'Star lager','STAR2','bottle',5.000,0.000,700.00,NULL,1),(4,3,'Old soap','','pcs',0.000,0.000,0.00,NULL,0);

CREATE TABLE `pos_categories` (`id` int, `name` varchar(60), `slug` varchar(60), `icon` varchar(30), `sort_order` int, `parent_id` int, `is_active` tinyint(1), PRIMARY KEY (`id`));
INSERT INTO `pos_categories` VALUES (1,'Beer','beer',NULL,1,NULL,1),(2,'Mains','mains',NULL,2,NULL,1);
CREATE TABLE `pos_menu_items` (`id` int, `category_id` int, `name` varchar(120), `description` text, `price` decimal(12,2), `cost_price` decimal(12,2), `image_url` varchar(255), `prep_time_mins` int, `production_area` varchar(20), `is_prepared` tinyint(1), `sort_order` int, `is_available` tinyint(1), PRIMARY KEY (`id`));
INSERT INTO `pos_menu_items` VALUES (1,1,'Star lager',NULL,1500.00,700.00,NULL,0,'bar',0,1,1),(2,2,'Jollof rice & chicken','Party jollof',6500.00,2600.00,NULL,20,'kitchen',1,2,1),(3,2,'Old dish',NULL,100.00,NULL,NULL,0,'kitchen',1,3,0);

CREATE TABLE `roles` (`id` int, `name` varchar(50), `is_system` tinyint(1), PRIMARY KEY (`id`));
INSERT INTO `roles` VALUES (1,'Super Admin',1),(2,'Receptionist',0),(3,'Housekeeper',0),(4,'Barman',0),(5,'Chef',0);
CREATE TABLE `users` (`id` int, `role_id` int, `first_name` varchar(60), `last_name` varchar(60), `email` varchar(120), `phone` varchar(30), `username` varchar(60), `password_hash` varchar(255), `is_active` tinyint(1), PRIMARY KEY (`id`));
INSERT INTO `users` VALUES (1,1,'Owner','Boss','owner@hotel.ng',NULL,'admin','$2b$12$abc',1),(2,2,'Amaka','Nwosu','amaka@hotel.ng',NULL,'amaka','$2b$12$def',1),(3,3,'Joy','Okon',NULL,NULL,'joy','$2b$12$ghi',1),(4,4,'Emeka','Obi',NULL,NULL,'emeka','$2b$12$jkl',1),(5,5,'Bisi','Ade',NULL,NULL,'chef','$2b$12$mno',1),(6,2,'Former','Staff',NULL,NULL,'gone','$2b$12$pqr',0);
/*!40101 SET CHARACTER_SET_CLIENT=@OLD_CHARACTER_SET_CLIENT */;
-- Dump completed on 2026-12-12  7:00:00

CREATE TABLE `parking_registry` (`id` int NOT NULL AUTO_INCREMENT, `booking_id` int, `plate_number` varchar(20), `status` varchar(20), PRIMARY KEY (`id`));
INSERT INTO `parking_registry` VALUES (1,10,'kja 123 xy','active');
