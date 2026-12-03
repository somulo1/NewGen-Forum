-- Call recording. Each organisation has its own data key, kept only sealed with the service's key-encryption key; every
-- recording file is encrypted with it in authenticated chunks. Recordings are deleted when the organisation's retention ends.
alter table cc.orgs
  add column record_calls   bool not null default false,
  add column recording_days int  not null default 90 check (recording_days between 1 and 3650);

create table cc.org_keys (
  org_id     uuid primary key references cc.orgs on delete cascade,
  dek_enc    bytea not null,
  created_at timestamptz not null default now()
);

create table cc.recordings (
  id           uuid primary key default uuidv7(),
  org_id       uuid not null references cc.orgs on delete cascade,
  call_id      uuid not null,
  call_started timestamptz not null,
  part         int not null default 1 check (part between 1 and 1000),
  duration_ms  int not null default 0,
  bytes        bigint not null default 0,
  path         text not null check (path ~ '^[0-9a-f/-]+\.ccr$'),
  created_at   timestamptz not null default now(),
  expires_at   timestamptz not null,
  unique (call_id, part)
);
create index recordings_org_call on cc.recordings (org_id, call_id);
create index recordings_org_created on cc.recordings (org_id, created_at desc);
create index recordings_expiry on cc.recordings (expires_at);

alter table cc.org_keys enable row level security;
alter table cc.recordings enable row level security;
create policy org_only on cc.org_keys using (org_id = cc.current_org()) with check (org_id = cc.current_org());
create policy org_only on cc.recordings using (org_id = cc.current_org()) with check (org_id = cc.current_org());

do $$
begin
  if exists (select 1 from pg_roles where rolname = 'callcenter_app') then
    grant select, insert on cc.org_keys to callcenter_app;
    grant select, insert, delete on cc.recordings to callcenter_app;
  end if;
end $$;
