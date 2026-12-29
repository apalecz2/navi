-- 0010_conversation_handled_at: the inbound queue is the conversations table.
--
-- An accepted message used to wait in memory, so a restart lost it. handled_at
-- is NULL on an inbound message the agent has not worked through yet, and the
-- conversation loop reads those rows oldest first.
--
-- Every message already stored counts as handled. Without the UPDATE the first
-- start would answer the whole history again.

ALTER TABLE conversations ADD COLUMN handled_at TEXT;

UPDATE conversations SET handled_at = created_at WHERE role = 'user';

CREATE INDEX idx_conv_waiting ON conversations(created_at, id)
  WHERE role = 'user' AND handled_at IS NULL;
