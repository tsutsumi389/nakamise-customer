-- 住所帳とお気に入りの問い合わせは、どれも member で絞る。知らせを作るときだけ、商品で絞る。

-- 1人の住所帳とお気に入りの変更を1つずつ行い、件数といつもの届け先が崩れるのを防ぐ。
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

-- name: ListFavorites :many
SELECT f.product_id, f.added_at, p.shop_id, s.name AS shop_name, p.name, p.image_url, p.min_price_yen, p.max_price_yen,
    (p.published AND p.min_price_yen > 0 AND s.active)::boolean AS available,
    EXISTS (SELECT FROM skus k JOIN stocks t ON t.sku_id = k.id WHERE k.product_id = p.id AND k.active AND t.available > 0) AS in_stock
FROM favorites f JOIN products p ON p.id = f.product_id JOIN shops s ON s.shop_id = p.shop_id
WHERE f.member = $1 ORDER BY f.added_at DESC, f.product_id;

-- name: HasFavorite :one
SELECT EXISTS (SELECT FROM favorites WHERE member = $1 AND product_id = $2);

-- name: CountFavorites :one
SELECT count(*) FROM favorites WHERE member = $1;

-- 価格が変わる途中の古い価格を覚えないように、商品を占有して読む。
-- name: LockProductPrice :one
SELECT p.min_price_yen FROM products p JOIN shops s ON s.shop_id = p.shop_id AND s.active
WHERE p.id = $1 AND p.published AND p.min_price_yen > 0 FOR SHARE OF p;

-- name: InsertFavorite :exec
INSERT INTO favorites (member, product_id, price_yen) VALUES ($1, $2, $3);

-- name: DeleteFavorite :exec
DELETE FROM favorites WHERE member = $1 AND product_id = $2;

-- name: WantsNotice :one
SELECT NOT EXISTS (SELECT FROM notice_optouts WHERE member = $1);

-- name: StopNotice :exec
INSERT INTO notice_optouts (member) VALUES ($1) ON CONFLICT DO NOTHING;

-- name: StartNotice :exec
DELETE FROM notice_optouts WHERE member = $1;

-- name: SetShopName :exec
INSERT INTO shops (shop_id, name, name_revision) VALUES ($1, $2, $3)
ON CONFLICT (shop_id) DO UPDATE SET name = excluded.name, name_revision = excluded.name_revision WHERE shops.name_revision < excluded.name_revision;

-- name: SetShopActive :exec
INSERT INTO shops (shop_id, active, revision) VALUES ($1, $2, $3)
ON CONFLICT (shop_id) DO UPDATE SET active = excluded.active, revision = excluded.revision WHERE shops.revision < excluded.revision;

-- name: SaveProduct :execrows
INSERT INTO products (id, shop_id, revision, published, name, image_url, min_price_yen, max_price_yen) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (id) DO UPDATE SET revision = excluded.revision, published = excluded.published, name = excluded.name,
    image_url = excluded.image_url, min_price_yen = excluded.min_price_yen, max_price_yen = excluded.max_price_yen
WHERE products.revision < excluded.revision;

-- name: SaveSku :exec
INSERT INTO skus (id, product_id, active) VALUES ($1, $2, $3) ON CONFLICT (id) DO UPDATE SET active = excluded.active;

-- name: LockStock :one
SELECT * FROM stocks WHERE sku_id = $1 FOR UPDATE;

-- 売り切れの間に届いた知らせでは、売り切れた時刻を変えない。
-- name: SetStock :execrows
INSERT INTO stocks AS s (sku_id, available, revision, sold_out_at)
VALUES (sqlc.arg(sku_id), sqlc.arg(available)::bigint, sqlc.arg(revision), CASE WHEN sqlc.arg(available)::bigint <= 0 THEN sqlc.arg(occurred_at)::timestamptz END)
ON CONFLICT (sku_id) DO UPDATE SET available = excluded.available, revision = excluded.revision,
    sold_out_at = CASE WHEN excluded.available <= 0 AND s.available > 0 THEN excluded.sold_out_at ELSE s.sold_out_at END
WHERE s.revision < excluded.revision;

-- 知らせる会員を返し、値下げの元の価格を新しい価格に書き換える。知らせを受け取らない会員も、価格は書き換える。
-- name: TakePriceDrops :many
WITH dropped AS (
    SELECT f.member, f.product_id, f.price_yen FROM favorites f
    JOIN products p ON p.id = f.product_id AND p.published JOIN shops s ON s.shop_id = p.shop_id AND s.active
    WHERE f.product_id = $1 AND f.price_yen > sqlc.arg(new_price_yen)::bigint FOR UPDATE OF f
)
UPDATE favorites f SET price_yen = sqlc.arg(new_price_yen)::bigint FROM dropped d WHERE f.member = d.member AND f.product_id = d.product_id
RETURNING f.member, d.price_yen AS old_price_yen, NOT EXISTS (SELECT FROM notice_optouts o WHERE o.member = f.member) AS notice;

-- 知らせる会員を返す。同じ商品の再入荷は、notified_before より後に知らせた会員には知らせない。
-- name: TakeRestocks :many
UPDATE favorites f SET restocked_at = sqlc.arg(occurred_at)::timestamptz
FROM skus k JOIN products p ON p.id = k.product_id AND p.published JOIN shops s ON s.shop_id = p.shop_id AND s.active
WHERE k.id = sqlc.arg(sku_id) AND k.active AND f.product_id = p.id AND f.added_at <= sqlc.arg(occurred_at)
    AND (f.restocked_at IS NULL OR f.restocked_at <= sqlc.arg(notified_before)::timestamptz)
    AND NOT EXISTS (SELECT FROM notice_optouts o WHERE o.member = f.member)
RETURNING f.member, f.product_id, p.shop_id;
