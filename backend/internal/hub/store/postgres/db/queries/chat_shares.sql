-- name: CreateChatShare :exec
INSERT INTO chat_shares (user_id, worker_id, agent_id)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, agent_id) DO NOTHING;

-- name: DeleteChatShare :exec
DELETE FROM chat_shares WHERE user_id = $1 AND agent_id = $2;

-- name: DeleteChatSharesByUser :exec
DELETE FROM chat_shares WHERE user_id = $1;

-- name: DeleteChatSharesByUserAndAgents :exec
DELETE FROM chat_shares
WHERE user_id = sqlc.arg(user_id) AND agent_id = ANY(sqlc.arg(agent_ids)::TEXT[]);

-- name: ListChatSharesByUser :many
SELECT * FROM chat_shares WHERE user_id = $1
ORDER BY created_at, agent_id;

-- name: ListChatSharesByWorkerOwner :many
SELECT cs.* FROM chat_shares cs
JOIN workers w ON w.id = cs.worker_id
WHERE w.registered_by = $1 AND w.deleted_at IS NULL
ORDER BY cs.user_id, cs.created_at, cs.agent_id;
