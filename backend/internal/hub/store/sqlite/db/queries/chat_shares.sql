-- name: CreateChatShare :exec
INSERT INTO chat_shares (user_id, worker_id, agent_id)
VALUES (?, ?, ?)
ON CONFLICT (user_id, agent_id) DO NOTHING;

-- name: DeleteChatShare :exec
DELETE FROM chat_shares WHERE user_id = ? AND agent_id = ?;

-- name: DeleteChatSharesByUser :exec
DELETE FROM chat_shares WHERE user_id = ?;

-- name: DeleteChatSharesByUserAndAgents :exec
DELETE FROM chat_shares
WHERE user_id = sqlc.arg(user_id) AND agent_id IN (sqlc.slice('agent_ids'));

-- name: ListChatSharesByUser :many
SELECT * FROM chat_shares WHERE user_id = ?
ORDER BY created_at, agent_id;

-- name: ListChatSharesByWorkerOwner :many
SELECT cs.* FROM chat_shares cs
JOIN workers w ON w.id = cs.worker_id
WHERE w.registered_by = ? AND w.deleted_at IS NULL
ORDER BY cs.user_id, cs.created_at, cs.agent_id;
