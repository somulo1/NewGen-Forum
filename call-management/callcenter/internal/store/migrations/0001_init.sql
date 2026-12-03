-- Call service schema. Every organisation's rows are separated by row-level security: the application role sees only
-- the organisation set in cc.org for its transaction. Lookups that must happen before the organisation is known (an
-- inbound number, a device signing in) go through the security-definer functions at the end, which return only what is needed.
create schema if not exists cc;

create function cc.current_org() returns uuid language sql stable as
$$ select nullif(current_setting('cc.org', true), '')::uuid $$;

create table cc.orgs (
  org_id            uuid primary key,
  slug              text not null unique check (slug ~ '^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$'),
  country           text not null default 'KE' check (country ~ '^[A-Z]{2}$'),
  timezone          text not null default 'Africa/Nairobi',
  channel_limit     int  not null default 30 check (channel_limit between 1 and 100000),
  daily_minutes_cap int  not null default 10000 check (daily_minutes_cap >= 0),
  status            text not null default 'active' check (status in ('active', 'suspended')),
  created_at        timestamptz not null default now()
);

create table cc.trunks (
  id       uuid primary key default uuidv7(),
  name     text not null unique,
  endpoint text not null unique check (endpoint ~ '^[a-z0-9-]{1,40}$'),
  priority int  not null default 100,
  active   bool not null default true
);

create table cc.dids (
  id         uuid primary key default uuidv7(),
  e164       text not null unique check (e164 ~ '^\+[1-9][0-9]{6,14}$'),
  org_id     uuid references cc.orgs on delete set null,
  trunk_id   uuid references cc.trunks,
  label      text not null default '' check (length(label) <= 80),
  route      jsonb not null default '{"type": "none"}',
  hours_id   uuid,
  created_at timestamptz not null default now()
);
create index dids_org on cc.dids (org_id);

create table cc.hours (
  id       uuid primary key default uuidv7(),
  org_id   uuid not null references cc.orgs on delete cascade,
  name     text not null check (length(name) between 1 and 80),
  weekly   jsonb not null default '{}',
  holidays jsonb not null default '[]'
);
alter table cc.dids add foreign key (hours_id) references cc.hours on delete set null;

create table cc.extensions (
  id           uuid primary key default uuidv7(),
  org_id       uuid not null references cc.orgs on delete cascade,
  number       text not null check (number ~ '^[1-9][0-9]{1,5}$'),
  person_id    uuid,
  display_name text not null check (length(display_name) between 1 and 80),
  direct_did   uuid references cc.dids on delete set null,
  active       bool not null default true,
  created_at   timestamptz not null default now(),
  unique (org_id, number),
  unique (org_id, person_id)
);

create table cc.devices (
  id           uuid primary key default uuidv7(),
  org_id       uuid not null references cc.orgs on delete cascade,
  extension_id uuid not null references cc.extensions on delete cascade,
  kind         text not null check (kind in ('web', 'app', 'desk')),
  label        text not null default '' check (length(label) <= 80),
  created_at   timestamptz not null default now(),
  last_seen    timestamptz,
  revoked_at   timestamptz
);
create index devices_live on cc.devices (extension_id) where revoked_at is null;

create table cc.outbound_rules (
  org_id             uuid primary key references cc.orgs on delete cascade,
  allow              jsonb not null default '{"mobile": true, "landline": true, "tollfree": true, "emergency": true, "international": false, "premium": false}',
  per_person_per_min int   not null default 6 check (per_person_per_min between 1 and 120)
);

create table cc.calls (
  id             uuid not null,
  org_id         uuid not null,
  started_at     timestamptz not null,
  direction      text not null check (direction in ('in', 'out')),
  from_e164      text not null default '',
  to_e164        text not null default '',
  did            text not null default '',
  caller_id      text not null default '',
  trunk_id       uuid,
  extension_id   uuid,
  person_id      uuid,
  device_id      uuid,
  status         text not null,
  result         text not null default '',
  answered_at    timestamptz,
  ended_at       timestamptz,
  ring_ms        int not null default 0,
  talk_ms        int not null default 0,
  hung_up_by     text not null default '',
  engine_node    text not null default '',
  primary key (id, started_at)
) partition by range (started_at);
create index calls_org_time on cc.calls (org_id, started_at desc, id desc);
create index calls_person_time on cc.calls (person_id, started_at desc);
create index calls_from on cc.calls (org_id, from_e164);
create index calls_to on cc.calls (org_id, to_e164);

create table cc.call_events (
  id      bigint generated always as identity,
  org_id  uuid not null,
  call_id uuid not null,
  at      timestamptz not null default now(),
  type    text not null,
  payload jsonb not null default '{}',
  primary key (id, at)
) partition by range (at);
create index call_events_call on cc.call_events (call_id, at);

create table cc.audit_events (
  id        bigint generated always as identity primary key,
  org_id    uuid not null,
  at        timestamptz not null default now(),
  actor     text not null,
  action    text not null,
  target    text not null default '',
  details   json  not null default '{}',  -- json keeps the exact text the hash covers
  prev_hash bytea,
  hash      bytea not null
);
create index audit_org on cc.audit_events (org_id, id desc);

-- monthly partitions for the call tables, from last month to `ahead` months on
create function cc.ensure_partitions(ahead int) returns void language plpgsql as $$
declare m date; t text;
begin
  for i in -1..ahead loop
    m := (date_trunc('month', now()) + make_interval(months => i))::date;
    foreach t in array array['calls', 'call_events'] loop
      execute format('create table if not exists cc.%I partition of cc.%I for values from (%L) to (%L)',
        t || '_' || to_char(m, 'YYYYMM'), t, m, (m + interval '1 month')::date);
    end loop;
  end loop;
end $$;
select cc.ensure_partitions(3);

do $$
declare t text;
begin
  foreach t in array array['orgs', 'dids', 'hours', 'extensions', 'devices', 'outbound_rules', 'calls', 'call_events', 'audit_events'] loop
    execute format('alter table cc.%I enable row level security', t);
    execute format('create policy org_only on cc.%I using (org_id = cc.current_org()) with check (org_id = cc.current_org())', t);
  end loop;
end $$;

-- An inbound number: which organisation owns it and what its route says.
create function cc.route_for_did(p_e164 text)
returns table (org_id uuid, did_id uuid, route jsonb, hours_id uuid, slug text, timezone text, status text)
language sql stable security definer set search_path = cc, pg_temp as $$
  select d.org_id, d.id, d.route, d.hours_id, o.slug, o.timezone, o.status
  from cc.dids d join cc.orgs o on o.org_id = d.org_id where d.e164 = p_e164
$$;

-- A device signing in or calling: is it live, and which extension and organisation is it?
create function cc.device_identity(p_device uuid)
returns table (org_id uuid, slug text, extension_id uuid, number text, person_id uuid, live bool)
language sql stable security definer set search_path = cc, pg_temp as $$
  select v.org_id, o.slug, e.id, e.number, e.person_id,
         (v.revoked_at is null and e.active and o.status = 'active')
  from cc.devices v join cc.extensions e on e.id = v.extension_id join cc.orgs o on o.org_id = v.org_id
  where v.id = p_device
$$;

revoke all on all functions in schema cc from public;

do $$
begin
  if exists (select 1 from pg_roles where rolname = 'callcenter_app') then
    grant usage on schema cc to callcenter_app;
    grant select, insert, update, delete on all tables in schema cc to callcenter_app;
    revoke update, delete on cc.audit_events from callcenter_app;
    grant select on cc.trunks to callcenter_app;
    revoke insert, update, delete on cc.trunks from callcenter_app;
    grant execute on function cc.current_org(), cc.route_for_did(text), cc.device_identity(uuid) to callcenter_app;
  end if;
end $$;
