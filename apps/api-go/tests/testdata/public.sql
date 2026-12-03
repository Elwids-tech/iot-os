-- The few tables of the PHP application's schema that the Go application touches
-- before anything is ported: the claim, the heartbeats, and what a claim counts or
-- clears. Phase 2 replaces this file with a schema exported from a database the PHP
-- and runtime migrations prepared (spec 041, T024); until then it is kept by hand, in
-- step with apps/api/database/migrations.

CREATE TABLE public.migrations (
    id serial PRIMARY KEY,
    migration varchar(255) NOT NULL,
    batch integer NOT NULL
);

CREATE TABLE public.api_build (
    id smallint PRIMARY KEY,
    implementation text NOT NULL,
    claimed_at timestamptz NOT NULL,
    claimed_by text,
    previous text,
    CONSTRAINT api_build_one_row CHECK (id = 1),
    CONSTRAINT api_build_implementation CHECK (implementation IN ('php', 'go'))
);
INSERT INTO public.api_build (id, implementation, claimed_at) VALUES (1, 'php', now());

CREATE TABLE public.operation_heartbeats (
    name varchar(255) PRIMARY KEY,
    seen_at bigint NOT NULL
);

CREATE TABLE public.jobs (
    id bigserial PRIMARY KEY,
    queue varchar(255) NOT NULL,
    payload text NOT NULL,
    attempts smallint NOT NULL,
    reserved_at integer,
    available_at integer NOT NULL,
    created_at integer NOT NULL
);

CREATE TABLE public.sessions (
    id varchar(255) PRIMARY KEY,
    user_id bigint,
    ip_address varchar(45),
    user_agent text,
    payload text NOT NULL,
    last_activity integer NOT NULL
);

CREATE SCHEMA api_go;
