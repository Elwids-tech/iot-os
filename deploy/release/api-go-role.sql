-- The Go API's database role in a release (spec 041, FR-014, T084): the release's
-- form of tooling/api-go/role.sql, for its roles (iot_api owns `public` and `api_go`,
-- iot_runtime owns `device_runtime`) and its database `iot`.
--
-- manage.py runs it as postgres before `api:claim`, with __API_GO_DB_PASSWORD__ replaced by the generated password. Safe to run again.
--
--   api_go          create and change its own tables (sessions, queue, cache, migrations)
--   public          read and write rows; nothing on structure
--   device_runtime  read and write rows; nothing on structure
--
-- iot_api may read and clear them too: the way back to a release that still had PHP needs
-- it, where its claim reads this application's queue and heartbeats and ends its sessions.

DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'iot_api_go') THEN
    CREATE ROLE iot_api_go LOGIN;
  END IF;
END
$$;
ALTER ROLE iot_api_go LOGIN PASSWORD '__API_GO_DB_PASSWORD__';
ALTER ROLE iot_api_go IN DATABASE iot SET search_path = api_go, public;
GRANT CONNECT ON DATABASE iot TO iot_api_go;

GRANT USAGE, CREATE ON SCHEMA api_go TO iot_api_go;
GRANT SELECT, DELETE ON ALL TABLES IN SCHEMA api_go TO iot_api;
ALTER DEFAULT PRIVILEGES FOR ROLE iot_api_go IN SCHEMA api_go GRANT SELECT, DELETE ON TABLES TO iot_api;

GRANT USAGE ON SCHEMA public TO iot_api_go;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO iot_api_go;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO iot_api_go;
ALTER DEFAULT PRIVILEGES FOR ROLE iot_api IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO iot_api_go;
ALTER DEFAULT PRIVILEGES FOR ROLE iot_api IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO iot_api_go;

GRANT USAGE ON SCHEMA device_runtime TO iot_api_go;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA device_runtime TO iot_api_go;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA device_runtime TO iot_api_go;
ALTER DEFAULT PRIVILEGES FOR ROLE iot_runtime IN SCHEMA device_runtime GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO iot_api_go;
ALTER DEFAULT PRIVILEGES FOR ROLE iot_runtime IN SCHEMA device_runtime GRANT USAGE, SELECT ON SEQUENCES TO iot_api_go;
