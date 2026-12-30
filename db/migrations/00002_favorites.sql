-- +goose Up
-- 会員のお気に入り。price_yen より安くなったら知らせ、知らせた価格に書き換える
CREATE TABLE favorites (
    member       text NOT NULL,
    product_id   uuid NOT NULL,
    price_yen    bigint NOT NULL,
    added_at     timestamptz NOT NULL DEFAULT now(),
    -- 最後に再入荷を知らせた時刻
    restocked_at timestamptz,
    PRIMARY KEY (member, product_id)
);
CREATE INDEX favorites_product ON favorites (product_id);

-- お気に入りの知らせを受け取らない会員
CREATE TABLE notice_optouts (
    member text PRIMARY KEY
);

-- 以下は、一覧の表示と知らせのための写し
CREATE TABLE shops (
    shop_id       text PRIMARY KEY,
    name          text NOT NULL DEFAULT '',
    name_revision bigint NOT NULL DEFAULT -1,
    active        boolean NOT NULL DEFAULT false,
    revision      bigint NOT NULL DEFAULT -1
);

CREATE TABLE products (
    id            uuid PRIMARY KEY,
    shop_id       text NOT NULL,
    revision      bigint NOT NULL,
    published     boolean NOT NULL,
    name          text NOT NULL,
    image_url     text NOT NULL,
    -- 販売中のSKUがなければ 0
    min_price_yen bigint NOT NULL,
    max_price_yen bigint NOT NULL
);

CREATE TABLE skus (
    id         uuid PRIMARY KEY,
    product_id uuid NOT NULL REFERENCES products,
    active     boolean NOT NULL
);
CREATE INDEX skus_product ON skus (product_id) WHERE active;

-- 商品より先に届くことがあるので、SKUとは分けて持つ
CREATE TABLE stocks (
    sku_id      uuid PRIMARY KEY,
    available   bigint NOT NULL,
    revision    bigint NOT NULL,
    -- 最後に売り切れた時刻。売り切れたことがなければ空
    sold_out_at timestamptz
);

-- +goose Down
DROP TABLE stocks, skus, products, shops, notice_optouts, favorites;
