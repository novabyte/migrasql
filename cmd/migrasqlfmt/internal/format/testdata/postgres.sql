-- +migrate Up
create table if not exists public.users (id bigint generated always as identity primary key, email text not null unique, display_name varchar(100), settings jsonb not null default '{}'::jsonb, tags text[] not null default '{}', created_at timestamp with time zone not null default now(), constraint users_email_check check (email <> '' and position('@' in email) > 1));
create unique index concurrently if not exists users_lower_email_idx on public.users using btree (lower(email)) include (display_name) where deleted_at is null;
alter table users add column status text not null default 'active', add constraint users_status_check check (status in ('active', 'disabled', 'deleted')), alter column display_name type varchar(200);
alter table users rename column display_name to name;
comment on table users is 'People who can sign in.';
create type mood as enum ('sad', 'ok', 'happy');
create view active_users as select id, email, name from users where status = 'active';
create materialized view user_counts as select status, count(*) as n from users group by status with no data;
select u.id, u.email, coalesce(u.name, '') as name, count(o.id) filter (where o.paid) as paid_orders, sum(o.total) over (partition by u.id order by o.created_at rows between unbounded preceding and current row) as running_total from users u left join orders o on o.user_id = u.id and o.deleted_at is null cross join lateral (select max(created_at) as last_seen from sessions s where s.user_id = u.id) ls where u.settings @> '{"beta": true}' and u.tags && array['admin'] and (u.created_at between now() - interval '30 days' and now() or u.id = any($1::bigint[])) group by u.id, u.email, u.name having count(o.id) > 0 order by paid_orders desc nulls last, u.id limit 50 offset 100;
with recursive tree(id, parent_id, depth) as (select id, parent_id, 0 from nodes where parent_id is null union all select n.id, n.parent_id, t.depth + 1 from nodes n join tree t on n.parent_id = t.id) select * from tree order by depth;
insert into users (email, name) select email, name from staging_users where not exists (select 1 from users where users.email = staging_users.email) on conflict (email) do nothing;
update users u set name = s.name, settings = u.settings || jsonb_build_object('source', 'import') from staging_users s where s.email = u.email and u.name is distinct from s.name returning u.id, u.name;
delete from sessions using users where sessions.user_id = users.id and users.status = 'deleted';
select id, data->>'kind' as kind, (data#>>'{a,b}')::int as ab, case status when 'a' then 1 when 'b' then 2 else 3 end from events where id=$1 and kind<>'x' and score>=1.5e-3 and -1 < delta;
create or replace function set_updated_at() returns trigger language plpgsql as $$
begin
    new.updated_at := now();
    return new;
end;
$$;
create trigger users_set_updated_at before update on users for each row when (old.* is distinct from new.*) execute function set_updated_at();
create policy users_owner on users as permissive for all to app_user using (id = current_setting('app.user_id')::bigint) with check (id = current_setting('app.user_id')::bigint);
grant select, insert, update, delete on all tables in schema public to app_user;
do $$ begin raise notice 'done'; end $$;
-- +migrate Down
drop table users;
