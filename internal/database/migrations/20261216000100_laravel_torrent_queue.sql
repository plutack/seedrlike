-- +goose Up
-- +goose NO TRANSACTION
CREATE TABLE IF NOT EXISTS seedrlike_queue_jobs (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    queue VARCHAR(255) NOT NULL,
    payload LONGTEXT NOT NULL,
    attempts INT NOT NULL DEFAULT 0,
    reserved_at DATETIME(6) NULL,
    available_at DATETIME(6) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    INDEX (queue, id)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS seedrlike_queue_failed_jobs (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    job_id VARCHAR(36) NOT NULL UNIQUE,
    connection VARCHAR(255) NOT NULL,
    queue VARCHAR(255) NOT NULL,
    payload LONGTEXT NOT NULL,
    error LONGTEXT NOT NULL,
    failed_at DATETIME(6) NOT NULL,
    INDEX (connection, queue, failed_at)
) ENGINE=InnoDB;

-- +goose Down
DROP TABLE IF EXISTS seedrlike_queue_failed_jobs;
DROP TABLE IF EXISTS seedrlike_queue_jobs;
