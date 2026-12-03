-- Run once as ccowner before the first start. callsvc migrates with ccowner (CC_MIGRATE_URL) and serves
-- with callsvc_app (CC_DATABASE_URL), which row-level security confines to one organisation per request.
create role callsvc_app login password 'CHANGE_ME' nosuperuser nocreatedb nocreaterole noinherit;
grant connect on database cc to callsvc_app;
revoke create on schema public from public;
