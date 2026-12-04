-- Phone menus (IVR), the spoken prompts (text and the voice's audio), voicemail left by callers, call-back requests, and
-- each call's journey through the menus.
create table cc.prompts (
  id         uuid primary key default uuidv7(),
  org_id     uuid not null references cc.orgs on delete cascade,
  name       text not null check (name ~ '^[a-z_]{1,40}(:[0-9a-f-]{36})?$'),
  body       text not null check (length(body) between 1 and 2000),
  wav        bytea check (octet_length(wav) <= 8000000),
  updated_at timestamptz not null default now(),
  unique (org_id, name)
);

create table cc.menus (
  id          uuid primary key default uuidv7(),
  org_id      uuid not null references cc.orgs on delete cascade,
  name        text not null check (length(name) between 1 and 40),
  main        bool not null default false,
  timeout_sec int  not null default 8 check (timeout_sec between 3 and 30),
  retries     int  not null default 2 check (retries between 0 and 5),
  options     jsonb not null default '[]',
  created_at  timestamptz not null default now(),
  unique (org_id, name)
);
create unique index menus_one_main on cc.menus (org_id) where main;

create table cc.voicemails (
  id             uuid primary key default uuidv7(),
  org_id         uuid not null references cc.orgs on delete cascade,
  call_id        uuid not null unique,
  box            text not null check (length(box) between 1 and 80),
  queue_id       uuid references cc.queues on delete set null,
  from_e164      text not null default '',
  duration_ms    int not null default 0,
  bytes          bigint not null default 0,
  path           text not null check (path ~ '^[0-9a-f/-]+\.ccr$'),
  heard_at       timestamptz,
  created_at     timestamptz not null default now(),
  expires_at     timestamptz not null
);
create index voicemails_org_created on cc.voicemails (org_id, created_at desc);
create index voicemails_expiry on cc.voicemails (expires_at);

create table cc.callbacks (
  id         uuid primary key default uuidv7(),
  org_id     uuid not null references cc.orgs on delete cascade,
  call_id    uuid not null unique,
  number     text not null,
  queue_id   uuid references cc.queues on delete set null,
  queue_name text not null default '',
  status     text not null default 'waiting' check (status in ('waiting', 'called', 'dropped')),
  created_at timestamptz not null default now(),
  done_at    timestamptz
);
create index callbacks_org_status on cc.callbacks (org_id, status, created_at);

alter table cc.calls add column journey jsonb not null default '[]';

alter table cc.prompts enable row level security;
alter table cc.menus enable row level security;
alter table cc.voicemails enable row level security;
alter table cc.callbacks enable row level security;
create policy org_only on cc.prompts using (org_id = cc.current_org()) with check (org_id = cc.current_org());
create policy org_only on cc.menus using (org_id = cc.current_org()) with check (org_id = cc.current_org());
create policy org_only on cc.voicemails using (org_id = cc.current_org()) with check (org_id = cc.current_org());
create policy org_only on cc.callbacks using (org_id = cc.current_org()) with check (org_id = cc.current_org());

do $$
begin
  if exists (select 1 from pg_roles where rolname = 'callcenter_app') then
    grant select, insert, update, delete on cc.prompts, cc.menus, cc.callbacks to callcenter_app;
    grant select, insert, update, delete on cc.voicemails to callcenter_app;
  end if;
end $$;
