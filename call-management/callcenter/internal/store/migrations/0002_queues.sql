-- Call queues: callers wait (with music) until an agent of the queue is free, then ring agents in the queue's order.
create table cc.queues (
  id           uuid primary key default uuidv7(),
  org_id       uuid not null references cc.orgs on delete cascade,
  name         text not null check (length(name) between 1 and 80),
  strategy     text not null default 'longest_idle' check (strategy in ('ring_all', 'longest_idle', 'round_robin')),
  ring_sec     int  not null default 20 check (ring_sec between 5 and 120),
  max_wait_sec int  not null default 300 check (max_wait_sec between 10 and 3600),
  wrap_sec     int  not null default 10 check (wrap_sec between 0 and 600),
  max_callers  int  not null default 50 check (max_callers between 1 and 10000),
  overflow     jsonb not null default '{"action": "message"}',
  created_at   timestamptz not null default now(),
  unique (org_id, name)
);

create table cc.queue_members (
  queue_id     uuid not null references cc.queues on delete cascade,
  org_id       uuid not null references cc.orgs on delete cascade,
  extension_id uuid not null references cc.extensions on delete cascade,
  primary key (queue_id, extension_id)
);
create index queue_members_ext on cc.queue_members (extension_id);

-- Organisation-wide brakes against fraud: outbound calls a minute, and international calls a day.
alter table cc.outbound_rules
  add column org_per_min    int not null default 120 check (org_per_min between 1 and 100000),
  add column intl_per_day   int not null default 0 check (intl_per_day between 0 and 1000000);

alter table cc.queues enable row level security;
alter table cc.queue_members enable row level security;
create policy org_only on cc.queues using (org_id = cc.current_org()) with check (org_id = cc.current_org());
create policy org_only on cc.queue_members using (org_id = cc.current_org()) with check (org_id = cc.current_org());

do $$
begin
  if exists (select 1 from pg_roles where rolname = 'callcenter_app') then
    grant select, insert, update, delete on cc.queues, cc.queue_members to callcenter_app;
  end if;
end $$;
