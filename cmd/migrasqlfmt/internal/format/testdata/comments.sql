-- +migrate Up
-- Users and their settings.
--
-- Each user has one row.

/* A block comment
   on two lines, kept as written. */
create table users ( -- one row per user
    id bigint primary key, -- the key
    -- the address they sign in with
    email text not null, /* checked below */ name text
); -- after the statement
-- a comment on the next line
select a, -- first
    b /* second */, c
from t -- the table
where x = 1 -- one
    and y = 2;
select 'a'
    'b' as joined, 'c' 'd' as mysql_style;
insert into t (a) values (1) -- no semicolon before this comment
;
select /*+ IndexScan(t) */ * from t /*! STRAIGHT_JOIN */;


-- +migrate Down
-- +migrate StatementBegin
drop table users;
-- +migrate StatementEnd
-- the end
