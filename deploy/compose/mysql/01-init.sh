#!/bin/sh
set -eu

# Dynamically initializes the two logical databases and least-privilege accounts
# directly from Compose environment variables (no hardcoded credentials).
mysql -uroot -p"${MYSQL_ROOT_PASSWORD}" <<-EOSQL
  CREATE DATABASE IF NOT EXISTS agentscope_runtime CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
  CREATE DATABASE IF NOT EXISTS agentscope_recording CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

  CREATE USER IF NOT EXISTS 'as_migrator'@'%' IDENTIFIED BY '${MYSQL_MIGRATOR_PASSWORD}';
  ALTER USER 'as_migrator'@'%' IDENTIFIED BY '${MYSQL_MIGRATOR_PASSWORD}';
  GRANT ALL PRIVILEGES ON agentscope_runtime.* TO 'as_migrator'@'%';
  GRANT ALL PRIVILEGES ON agentscope_recording.* TO 'as_migrator'@'%';

  CREATE USER IF NOT EXISTS 'as_runtime'@'%' IDENTIFIED BY '${MYSQL_RUNTIME_PASSWORD}';
  ALTER USER 'as_runtime'@'%' IDENTIFIED BY '${MYSQL_RUNTIME_PASSWORD}';
  GRANT SELECT, INSERT, UPDATE, DELETE ON agentscope_runtime.* TO 'as_runtime'@'%';

  CREATE USER IF NOT EXISTS 'as_worker'@'%' IDENTIFIED BY '${MYSQL_WORKER_PASSWORD}';
  ALTER USER 'as_worker'@'%' IDENTIFIED BY '${MYSQL_WORKER_PASSWORD}';
  GRANT SELECT, INSERT, UPDATE ON agentscope_recording.* TO 'as_worker'@'%';

  CREATE USER IF NOT EXISTS 'as_recread'@'%' IDENTIFIED BY '${MYSQL_REC_READ_PASSWORD}';
  ALTER USER 'as_recread'@'%' IDENTIFIED BY '${MYSQL_REC_READ_PASSWORD}';
  GRANT SELECT ON agentscope_recording.* TO 'as_recread'@'%';

  FLUSH PRIVILEGES;
EOSQL
