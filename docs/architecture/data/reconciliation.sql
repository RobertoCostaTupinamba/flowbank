-- Reconciliação: cada linha devolvida é uma divergência. Resultado vazio = tudo confere.
-- Executar em BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY, para que todas as
-- verificações vejam o mesmo instante e transferências em andamento não gerem falso alarme.

-- 1. Saldo guardado na conta = soma dos seus lançamentos.
SELECT 'balance_matches_entries' AS check_name, a.id AS account_id, NULL::uuid AS transaction_id,
       coalesce(sum(e.amount_cents), 0)::bigint AS expected, a.balance_cents AS actual
  FROM accounts a LEFT JOIN ledger_entries e ON e.account_id = a.id
 GROUP BY a.id
HAVING coalesce(sum(e.amount_cents), 0) <> a.balance_cents

UNION ALL
-- 2. Saldo impresso em cada linha do extrato = soma acumulada até ela.
SELECT 'running_balance', account_id, transaction_id, running::bigint, balance_after_cents
  FROM (SELECT *, sum(amount_cents) OVER (PARTITION BY account_id ORDER BY id) AS running FROM ledger_entries) r
 WHERE running <> balance_after_cents

UNION ALL
-- 3. Transação concluída tem o débito na origem e o crédito no destino; rejeitada não tem nada.
SELECT 'transaction_entries', NULL, t.id,
       CASE t.status WHEN 'completed' THEN 2 ELSE 0 END,
       count(e.id) FILTER (WHERE (e.account_id = t.source_account_id      AND e.amount_cents = -t.amount_cents)
                              OR (e.account_id = t.destination_account_id AND e.amount_cents =  t.amount_cents))
  FROM transactions t LEFT JOIN ledger_entries e ON e.transaction_id = t.id
 GROUP BY t.id
HAVING count(e.id) <> CASE t.status WHEN 'completed' THEN 2 ELSE 0 END
    OR count(e.id) <> count(e.id) FILTER (WHERE (e.account_id = t.source_account_id      AND e.amount_cents = -t.amount_cents)
                                             OR (e.account_id = t.destination_account_id AND e.amount_cents =  t.amount_cents))

UNION ALL
-- 4. A soma de todas as contas, incluindo a de depósitos simulados, é zero.
SELECT 'ledger_sums_to_zero', NULL, NULL, 0, sum(balance_cents)::bigint
  FROM accounts HAVING sum(balance_cents) <> 0

UNION ALL
-- 5. Toda transferência ou estorno concluído gerou seu evento.
SELECT 'missing_event', NULL, t.id, 1, 0
  FROM transactions t
 WHERE t.status = 'completed' AND t.type IN ('transfer', 'reversal')
   AND NOT EXISTS (SELECT 1 FROM outbox_events o WHERE o.transaction_id = t.id AND o.type = t.type || '.completed.v1');
