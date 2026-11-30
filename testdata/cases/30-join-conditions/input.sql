select o.id from orders o
join accounts a on a.id = o.account_id
left join payments p
  on p.order_id = o.id
left join refunds r on (r.order_id = o.id)
left join notes n on (n.order_id = o.id and n.kind = 'refund')
left join tags t
  on (t.order_id = o.id and t.name = 'x' and t.active)
left join items i on i.order_id = o.id and i.qty > 0
left join flags f on (f.a = 1) and f.b = 2;
