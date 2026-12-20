-- +migrate Up
create table `orders` (`id` bigint unsigned not null auto_increment, `user_id` bigint unsigned not null, `status` enum('new','paid','shipped') not null default 'new', `total` decimal(10,2) not null default 0.00, `note` text comment 'free text', `created_at` datetime(6) not null default current_timestamp(6), primary key (`id`), key `orders_user_idx` (`user_id`), constraint `orders_user_fk` foreign key (`user_id`) references `users` (`id`) on delete cascade) engine=InnoDB default charset=utf8mb4 collate=utf8mb4_0900_ai_ci;
alter table orders add column paid_at datetime null after status, add index orders_paid_idx (paid_at), modify column note varchar(500) not null default '';
insert into counters (name, value) values ('orders', 1), ('users', 1) on duplicate key update value = value + values(value);
replace into settings (k, v) values ('mode', 'fast');
insert ignore into tags (name) values ('a');
select o.id, o.total, if(o.status = 'paid', 'yes', 'no') as paid, left(o.note, 10) as preview from `orders` o straight_join users u on u.id = o.user_id where o.total > 100 and u.email like '%@example.com' order by o.created_at desc limit 10;
set @total := (select sum(total) from orders);
create definer=`root`@`localhost` procedure close_orders(in cutoff datetime, out closed int)
begin
    declare done int default 0;
    declare continue handler for not found set done = 1;
    close_loop: loop
        update orders set status = 'shipped' where status = 'paid' and paid_at < cutoff limit 100;
        if row_count() = 0 then
            leave close_loop;
        elseif row_count() < 100 then
            set closed = closed + row_count();
        else
            set closed = closed + 100;
        end if;
    end loop close_loop;
    repeat set done = done + 1; until done > 3 end repeat;
    case when closed > 10 then set closed = 10; else set closed = closed; end case;
end;
create trigger orders_total_check before insert on orders for each row set new.total = greatest(new.total, 0);
create event purge_orders on schedule every 1 day starts '2026-01-01 00:00:00' do delete from orders where status = 'shipped' and created_at < now() - interval 1 year;
-- +migrate Down
drop procedure close_orders;
