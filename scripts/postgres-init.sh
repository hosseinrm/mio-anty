#!/bin/sh
set -eu
# Values pass through the environment and psql variables, never CLI arguments.
TGM_APP_PASSWORD="$(tr -d '\r\n' < /run/secrets/app_password)"
TGM_MIGRATOR_PASSWORD="$(tr -d '\r\n' < /run/secrets/migrator_password)"
if [ -z "$TGM_APP_PASSWORD" ] || [ -z "$TGM_MIGRATOR_PASSWORD" ]; then
  echo "Required PostgreSQL role password secret is empty." >&2
  exit 1
fi
export TGM_APP_PASSWORD TGM_MIGRATOR_PASSWORD
psql --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" --no-psqlrc --quiet --set ON_ERROR_STOP=1 --set "db=$POSTGRES_DB" <<'SQL'
\getenv app_password TGM_APP_PASSWORD
\getenv migrator_password TGM_MIGRATOR_PASSWORD
CREATE ROLE tgm_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD :'app_password';
CREATE ROLE tgm_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD :'migrator_password';
REVOKE ALL ON DATABASE :"db" FROM PUBLIC;
GRANT CONNECT ON DATABASE :"db" TO tgm_app, tgm_migrator;
GRANT CREATE ON DATABASE :"db" TO tgm_migrator;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
SQL
unset TGM_APP_PASSWORD TGM_MIGRATOR_PASSWORD

