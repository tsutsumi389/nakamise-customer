-- どの問い合わせも member で絞る。

-- 1人の住所帳の変更を1つずつ行い、件数といつもの届け先が崩れるのを防ぐ。
-- name: LockMember :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(member)::text, 0));

-- name: ListAddresses :many
SELECT * FROM addresses WHERE member = $1 ORDER BY is_default DESC, id DESC;

-- name: FindByKey :one
SELECT * FROM addresses WHERE member = $1 AND idempotency_key = $2;

-- name: CountAddresses :one
SELECT count(*) FROM addresses WHERE member = $1;

-- name: InsertAddress :one
INSERT INTO addresses (id, member, idempotency_key, recipient_name, postal_code, prefecture, address_line1, address_line2, phone_number, is_default)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *;

-- name: UpdateAddress :one
UPDATE addresses SET recipient_name = $3, postal_code = $4, prefecture = $5, address_line1 = $6, address_line2 = $7, phone_number = $8, updated_at = now()
WHERE member = $1 AND id = $2 RETURNING *;

-- name: DeleteAddress :exec
DELETE FROM addresses WHERE member = $1 AND id = $2;

-- name: ClearDefault :exec
UPDATE addresses SET is_default = false WHERE member = $1 AND is_default;

-- name: SetDefault :execrows
UPDATE addresses SET is_default = true WHERE member = $1 AND id = $2;

-- いつもの届け先がなくなったときだけ、一番新しいものをいつもの届け先にする。
-- name: EnsureDefault :exec
UPDATE addresses SET is_default = true
WHERE id = (SELECT a.id FROM addresses a WHERE a.member = $1 ORDER BY a.id DESC LIMIT 1)
  AND NOT EXISTS (SELECT FROM addresses a WHERE a.member = $1 AND a.is_default);
