-- What a person's own agent prepares over MCP waits for them in a conversation of the
-- portal's assistant (ADR-078): one for each agent connection and organization.
alter table public.assistant_conversations
    add column agent_connection_id bigint references public.agent_connections (id) on delete set null;
create unique index assistant_conversations_agent_connection_unique
    on public.assistant_conversations (agent_connection_id, organization_id) where agent_connection_id is not null;

-- The name of the agent whose call this was. Null for a reply of the portal's assistant.
alter table public.assistant_runs add column agent varchar(255);
