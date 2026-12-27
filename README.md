# nakamise-customer

会員の住所帳を扱います。

- 住所は1人20件まで登録できます。1件は「いつもの届け先」です。
- 会員は、自分の住所だけを読み書きできます。店舗と運営、他のサービスは読めません。
- 注文では、選んだ住所の写しを order が持ちます。後から住所帳を直しても、注文は変わりません。

## 開発

```sh
export TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/postgres
make check     # 形式、静的検査、テスト
make generate  # db/ を変えたあと
```

## 起動に必要な環境変数

`DATABASE_URL`、`NATS_URL`、`AUTH_ISSUER`、`AUTH_JWKS_URL`、`AUTH_AUDIENCE`。`PORT` の既定は 8080 です。
手元での起動は [nakamise-platform](https://github.com/tsutsumi389/nakamise-platform) を使います。

## 決まり

- テーブルへの問い合わせは、必ず `member` で絞ります。
- 氏名と住所は、イベント、操作の記録、ログに入れません。
- 他のサービスのDBは読みません。APIかイベントを使います。
- `db/migrations` の適用済みのファイルは変えず、新しい番号で足します。

## まだないもの

- 会員ランク、お知らせの配信の同意、退会。
