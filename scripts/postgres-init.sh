#!/bin/sh
set -eu
# Values pass through the environment and psql variables, never CLI arguments.
export TGM_APP_PASSWORD="$(cat /run/secrets/app_password)"
export TGM_MIGRATOR_PASSWORD="$(cat /run/secrets/migrator_password)"
psql --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" --no-psqlrc --quiet --set ON_ERROR_STOP=1 <<'SQL'
\getenv app_password TGM_APP_PASSWORD
\getenv migrator_password TGM_MIGRATOR_PASSWORD
CREATE ROLE tgm_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD :'app_password';
CREATE ROLE tgm_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD :'migrator_password';
REVOKE ALL ON DATABASE tgm FROM PUBLIC;
GRANT CONNECT ON DATABASE tgm TO tgm_app, tgm_migrator;
GRANT CREATE ON DATABASE tgm TO tgm_migrator;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
SQL
unset TGM_APP_PASSWORD TGM_MIGRATOR_PASSWORD
