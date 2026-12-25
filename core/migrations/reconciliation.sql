-- Reconciliação interna do core: cada linha devolvida é uma divergência. Resultado vazio = tudo confere.
-- Executado por core_worker. Executar em BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY, para que todas as
-- verificações vejam o mesmo instante e transferências em andamento não gerem falso alarme.
-- Entre serviços, quem confere é o audit: veja auditoria-e-risco.md.

-- 1. Saldo guardado na conta = soma dos seus lançamentos.
SELECT 'balance_matches_entries' AS check_name, a.id AS subject_id,
       coalesce(sum(e.amount_cents), 0)::bigint AS expected, a.balance_cents AS actual
  FROM accounts a LEFT JOIN ledger_entries e ON e.account_id = a.id
 GROUP BY a.id
HAVING coalesce(sum(e.amount_cents), 0) <> a.balance_cents

UNION ALL
-- 2. Saldo impresso em cada linha do extrato = soma acumulada até ela.
SELECT 'running_balance', transaction_id, running::bigint, balance_after_cents
  FROM (SELECT *, sum(amount_cents) OVER (PARTITION BY account_id ORDER BY id) AS running FROM ledger_entries) r
 WHERE running <> balance_after_cents

UNION ALL
-- 3. Transação concluída tem o débito na origem e o crédito no destino; rejeitada não tem nada.
SELECT 'transaction_entries', t.id,
       CASE t.status WHEN 'completed' THEN 2 ELSE 0 END,
       count(e.id) FILTER (WHERE (e.account_id = t.source_account_id      AND e.amount_cents = -t.amount_cents)
                              OR (e.account_id = t.destination_account_id AND e.amount_cents =  t.amount_cents))
  FROM transactions t LEFT JOIN ledger_entries e ON e.transaction_id = t.id
 GROUP BY t.id
HAVING count(e.id) <> CASE t.status WHEN 'completed' THEN 2 ELSE 0 END
    OR count(e.id) <> count(e.id) FILTER (WHERE (e.account_id = t.source_account_id      AND e.amount_cents = -t.amount_cents)
                                             OR (e.account_id = t.destination_account_id AND e.amount_cents =  t.amount_cents))

UNION ALL
-- 4. A soma de todas as contas, incluindo a contrapartida do provedor, é zero.
SELECT 'ledger_sums_to_zero', NULL, 0, sum(balance_cents)::bigint
  FROM accounts HAVING sum(balance_cents) <> 0

UNION ALL
-- 5. Toda transação gerou seu evento.
SELECT 'missing_event', t.id, 1, 0
  FROM transactions t
 WHERE NOT EXISTS (SELECT 1 FROM outbox_events o WHERE o.type = 'core.transaction.recorded.v1' AND o.data->>'id' = t.id::text)

UNION ALL
-- 6. Depósito creditado tem a sua transação. O inverso é garantido no COMMIT.
SELECT 'credited_deposit', d.id, 1, 0
  FROM deposits d
 WHERE d.status = 'credited' AND NOT EXISTS (SELECT 1 FROM transactions t WHERE t.deposit_id = d.id)

UNION ALL
-- 7. Estorno aprovado tem a sua transação. O inverso é garantido no COMMIT.
SELECT 'approved_reversal', r.id, 1, 0
  FROM reversal_requests r
 WHERE r.status = 'approved' AND NOT EXISTS (SELECT 1 FROM transactions t WHERE t.reverses_transaction_id = r.transaction_id)

UNION ALL
-- 8. Uso diário guardado = soma do dia: transferências para outras pessoas e depósitos pedidos.
SELECT 'daily_usage_' || kind, user_id, coalesce(s.total, 0)::bigint, coalesce(u.used_cents, 0)
  FROM daily_usage u FULL JOIN (
    SELECT src.user_id, t.business_day AS day, 'transfer' AS kind, sum(t.amount_cents) AS total
      FROM transactions t JOIN accounts src ON src.id = t.source_account_id JOIN accounts dst ON dst.id = t.destination_account_id
     WHERE t.type = 'transfer' AND t.status = 'completed' AND src.user_id <> dst.user_id
     GROUP BY 1, 2
     UNION ALL
    SELECT user_id, business_day, 'deposit', sum(amount_cents) FROM deposits GROUP BY 1, 2) s USING (user_id, day, kind)
 WHERE coalesce(u.used_cents, 0) <> coalesce(s.total, 0);
