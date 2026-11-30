select o.id
from orders as o
inner join accounts as a on a.id = o.account_id
left join payments as p
  on p.order_id = o.id
left join refunds as r on (r.order_id = o.id)
left join notes as n on (
  n.order_id = o.id
  and n.kind = 'refund'
)
left join tags as t
  on (
    t.order_id = o.id
    and t.name = 'x'
    and t.active
  )
left join items as i
  on i.order_id = o.id
  and i.qty > 0
left join flags as f
  on f.a = 1
  and f.b = 2;
