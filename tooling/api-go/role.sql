-- The Go API's database role (spec 041, FR-014, FR-015).
--
-- Run it as the role that owns the database, in that database, after
-- `platform:migrate` (it creates the schema `api_go`). It is safe to run again.
-- tooling/api-go/ensure-db-role runs it and then sets the role's password.
--
-- What the role may do:
--   api_go          create and change its own tables (sessions, queue, cache, migrations)
--   public          read and write rows; nothing on structure
--   device_runtime  read and write rows; nothing on structure
--
-- Tables the platform and runtime migrations create later are covered by the default
-- privileges below, as long as the same owner role runs those migrations.

DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'iot_api_go') THEN
    CREATE ROLE iot_api_go NOLOGIN;
  END IF;
END
$$;

GRANT USAGE, CREATE ON SCHEMA api_go TO iot_api_go;

-- Its unqualified table names resolve in `api_go` first, whatever opens the connection.
-- The application sets the same search path itself; this covers a psql session and
-- the framework's test connection, which does not run the application's statements.
DO $$
BEGIN
  EXECUTE format('ALTER ROLE iot_api_go IN DATABASE %I SET search_path = api_go, public', current_database());
END
$$;

GRANT USAGE ON SCHEMA public TO iot_api_go;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO iot_api_go;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO iot_api_go;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO iot_api_go;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO iot_api_go;

DO $$
BEGIN
  IF EXISTS (SELECT FROM pg_namespace WHERE nspname = 'device_runtime') THEN
    GRANT USAGE ON SCHEMA device_runtime TO iot_api_go;
    GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA device_runtime TO iot_api_go;
    GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA device_runtime TO iot_api_go;
    ALTER DEFAULT PRIVILEGES IN SCHEMA device_runtime GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO iot_api_go;
    ALTER DEFAULT PRIVILEGES IN SCHEMA device_runtime GRANT USAGE, SELECT ON SEQUENCES TO iot_api_go;
  END IF;
END
$$;
