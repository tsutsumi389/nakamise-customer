-- +goose Up
-- 会員の住所帳。個人情報なので、イベントと操作の記録には入れない。
CREATE TABLE addresses (
    id              uuid PRIMARY KEY,
    member          text NOT NULL,
    idempotency_key text NOT NULL,
    recipient_name  text NOT NULL,
    postal_code     text NOT NULL,
    prefecture      text NOT NULL,
    address_line1   text NOT NULL,
    address_line2   text NOT NULL,
    phone_number    text NOT NULL,
    is_default      boolean NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (member, idempotency_key)
);
-- いつもの届け先は1人に1件
CREATE UNIQUE INDEX addresses_default ON addresses (member) WHERE is_default;

-- +goose Down
DROP TABLE addresses;
