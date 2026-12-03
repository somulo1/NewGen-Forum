-- Bring your own carrier: an organisation may connect its own SIP trunks and numbers. A number only takes calls, and only
-- shows as caller ID, once verified: a call to it reached us through the organisation's own trunk, which only the
-- carrier account that holds the number can arrange. Platform numbers (assigned by the operator) count as verified.
alter table cc.trunks
  add column org_id      uuid references cc.orgs on delete cascade,
  add column host        text check (host ~ '^[a-z0-9.-]{1,253}$' or host ~ '^[0-9a-f:.]{2,45}$'),
  add column port        int check (port between 1 and 65535),
  add column transport   text check (transport in ('tls', 'tcp', 'udp')),
  add column username    text check (length(username) <= 128),
  add column secret_enc  bytea,
  add column register    bool not null default false,
  add column contact     text check (contact ~ '^[a-z0-9]{16,40}$'),
  add column inbound_ips inet[] not null default '{}',
  add column created_at  timestamptz not null default now();
alter table cc.trunks drop constraint trunks_name_key;
create unique index trunks_platform_name on cc.trunks (name) where org_id is null;
create unique index trunks_org_name on cc.trunks (org_id, name) where org_id is not null;
create index trunks_org on cc.trunks (org_id);

alter table cc.trunks enable row level security;
create policy see on cc.trunks for select using (org_id is null or org_id = cc.current_org());
create policy own on cc.trunks for all using (org_id = cc.current_org()) with check (org_id = cc.current_org());

alter table cc.dids add column verified_at timestamptz;
update cc.dids set verified_at = created_at;

create table cc.number_checks (
  did_id     uuid primary key references cc.dids on delete cascade,
  org_id     uuid not null references cc.orgs on delete cascade,
  expires_at timestamptz not null
);
alter table cc.number_checks enable row level security;
create policy org_only on cc.number_checks using (org_id = cc.current_org()) with check (org_id = cc.current_org());

-- An inbound number: who owns it, its route, the trunk it must arrive on, and whether it is verified or being checked.
drop function cc.route_for_did(text);
create function cc.route_for_did(p_e164 text)
returns table (org_id uuid, did_id uuid, route jsonb, hours_id uuid, slug text, timezone text, status text,
               trunk text, own_trunk bool, verified bool, checking bool)
language sql stable security definer set search_path = cc, pg_temp as $$
  select d.org_id, d.id, d.route, d.hours_id, o.slug, o.timezone, o.status,
         coalesce(t.endpoint, ''), t.org_id is not null, d.verified_at is not null,
         exists (select 1 from cc.number_checks c where c.did_id = d.id and c.expires_at > now())
  from cc.dids d join cc.orgs o on o.org_id = d.org_id left join cc.trunks t on t.id = d.trunk_id
  where d.e164 = p_e164
$$;

-- The verifying call arrived through the number's own trunk.
create function cc.verify_number(p_did uuid) returns void
language sql security definer set search_path = cc, pg_temp as $$
  update cc.dids set verified_at = now() where id = p_did and verified_at is null;
  delete from cc.number_checks where did_id = p_did;
$$;

-- An organisation claims a number for one of its trunks. A claim nobody verified within a day lapses, so a number
-- cannot be held hostage by an organisation that does not own it.
create function cc.claim_number(p_org uuid, p_e164 text, p_trunk uuid, p_label text) returns uuid
language plpgsql security definer set search_path = cc, pg_temp as $$
declare new_id uuid;
begin
  if not exists (select 1 from cc.trunks t where t.id = p_trunk and t.org_id = p_org) then
    raise exception 'not your trunk' using errcode = '42501';
  end if;
  delete from cc.dids where e164 = p_e164 and verified_at is null and created_at < now() - interval '1 day';
  insert into cc.dids (e164, org_id, trunk_id, label) values (p_e164, p_org, p_trunk, p_label) returning dids.id into new_id;
  return new_id;
end $$;

-- Addresses another organisation's trunk already accepts calls from (a carrier's addresses identify one trunk only).
create function cc.ips_taken(p_org uuid, p_ips inet[]) returns bool
language sql stable security definer set search_path = cc, pg_temp as $$
  select exists (select 1 from cc.trunks t, unnest(t.inbound_ips) a, unnest(p_ips) b
                 where t.org_id is distinct from p_org and (a >>= b or b >>= a))
$$;

revoke all on function cc.route_for_did(text), cc.verify_number(uuid), cc.claim_number(uuid, text, uuid, text), cc.ips_taken(uuid, inet[]) from public;

do $$
begin
  if exists (select 1 from pg_roles where rolname = 'callcenter_app') then
    grant select, insert, update, delete on cc.trunks, cc.number_checks to callcenter_app;
    grant execute on function cc.route_for_did(text), cc.verify_number(uuid), cc.claim_number(uuid, text, uuid, text),
      cc.ips_taken(uuid, inet[]) to callcenter_app;
  end if;
end $$;
