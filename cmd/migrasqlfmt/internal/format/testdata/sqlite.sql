-- +migrate Up
create table if not exists notes (id integer primary key autoincrement, body text not null, [order] integer not null default 0, created_at text not null default (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))) strict;
create table kv (k text primary key, v blob) without rowid;
insert or replace into kv (k, v) values ('version', x'01');
create trigger if not exists notes_touch after update of body on notes for each row when new.body <> old.body begin update notes set created_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now') where id = new.id; insert into log (msg) values ('touched ' || new.id); end;
select json_extract(v, '$.a') as a, k glob 'v*' from kv where k in ('a', 'b', 'c') union select 'x', 0;
pragma foreign_keys = on;
-- +migrate Down
drop trigger notes_touch;
