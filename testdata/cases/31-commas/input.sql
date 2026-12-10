-- each list keeps the commas it was written with
select id
  , name as n
  , status
  , created_at
from accounts;

select id, name, status, created_at from accounts;

with recent as (select * from orders where placed_at > now() - interval '1 day')
, totals as (select account_id, sum(amount) from recent group by account_id)
select * from totals;

create table notes (id integer
  , body text
  , created_at timestamptz);

update accounts set status = 'closed'
  , closed_at = now()
where id = 1;

-- a list on one line has no line-leading comma, so it gets trailing commas
select * from t where id in (1, 2, 3, 4);
