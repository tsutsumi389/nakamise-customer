package main

import (
	"fmt"
	"slices"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	catalogv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/catalog/v1"
	customerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1/customerv1connect"
	eventv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/event/v1"
	inventoryv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/inventory/v1"
	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"
	"github.com/tsutsumi389/nakamise-service-kit/authn"
	"github.com/tsutsumi389/nakamise-service-kit/event"
	"github.com/tsutsumi389/nakamise-service-kit/postgres"
	"github.com/tsutsumi389/nakamise-service-kit/testkit"
	"google.golang.org/protobuf/proto"
)

// mall は、ほかのサービスのイベントを届け、出したイベントを受け取る。
type mall struct {
	env
	sent int
	now  time.Time
}

func newMall(t *testing.T) *mall {
	m := &mall{env: start(t), now: time.Now()}
	m.publish(&sellerv1.ShopApproved{Name: "うつわ屋", Revision: 1})
	return m
}

func (m *mall) publish(e proto.Message) {
	m.Helper()
	m.sent++
	if err := postgres.InTx(m.Context(), m.app.DB, func(tx pgx.Tx) error {
		return event.NewOutbox("other").Add(m.Context(), tx, "a", m.now, e)
	}); err != nil {
		m.Fatal(err)
	}
	testkit.Eventually(m.T, "イベントの処理", func() bool {
		var n int
		return m.app.DB.QueryRow(m.Context(), `SELECT count(*) FROM kit.inbox`).Scan(&n) == nil && n == m.sent
	})
}

// notices は、知らせのイベントが出た会員を返す。
func (m *mall) notices(kind string) (members []string) {
	m.Helper()
	rows, err := m.app.DB.Query(m.Context(), `SELECT data FROM kit.outbox`)
	if err != nil {
		m.Fatal(err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		m.Fatal(err)
	}
	for _, b := range list {
		var e eventv1.Envelope
		if err := proto.Unmarshal(b, &e); err != nil {
			m.Fatal(err)
		}
		payload, err := e.GetPayload().UnmarshalNew()
		if err != nil {
			m.Fatal(err)
		}
		if n, ok := payload.(interface{ GetMemberSubject() string }); ok && string(payload.ProtoReflect().Descriptor().Name()) == kind {
			members = append(members, n.GetMemberSubject())
		}
	}
	slices.Sort(members)
	return members
}

func (m *mall) want(kind string, members ...string) {
	m.Helper()
	if got := m.notices(kind); !slices.Equal(got, members) {
		m.Fatalf("%s: got %v, want %v", kind, got, members)
	}
}

func (m *mall) stock(sku string, available, revision int64) {
	m.Helper()
	m.publish(&inventoryv1.StockChanged{SkuId: sku, Available: available, Revision: revision})
}

func item(price int64) *catalogv1.ProductChanged {
	return &catalogv1.ProductChanged{
		ProductId: uuid.NewV7().String(), Revision: 1, Status: catalogv1.ProductStatus_PRODUCT_STATUS_PUBLISHED,
		Content: &catalogv1.ProductContent{Name: "湯のみ", ImageUrls: []string{"https://img/1"}},
		Skus:    []*catalogv1.Sku{{Id: uuid.NewV7().String(), PriceYen: price, Active: true}},
	}
}

func add(e env, c customerv1connect.CustomerServiceClient, product string) error {
	_, err := c.AddFavorite(e.Context(), connect.NewRequest(&customerv1.AddFavoriteRequest{ProductId: product}))
	return err
}

func favorites(e env, c customerv1connect.CustomerServiceClient) *customerv1.ListFavoritesResponse {
	e.Helper()
	r, err := c.ListFavorites(e.Context(), connect.NewRequest(&customerv1.ListFavoritesRequest{}))
	if err != nil {
		e.Fatal(err)
	}
	return r.Msg
}

func TestFavorites(t *testing.T) {
	m := newMall(t)
	me, other := m.as(authn.KindMember, "m1"), m.as(authn.KindMember, "m2")
	p, draft := item(3000), item(100)
	draft.Status = catalogv1.ProductStatus_PRODUCT_STATUS_DRAFT
	m.publish(p)
	m.publish(draft)
	m.stock(p.GetSkus()[0].GetId(), 2, 1)

	for range 2 {
		if err := add(m.env, me, p.GetProductId()); err != nil {
			t.Fatal(err)
		}
	}
	got := favorites(m.env, me)
	if len(got.GetFavorites()) != 1 || !got.GetNotice() {
		t.Fatalf("got %v", got)
	}
	f := got.GetFavorites()[0]
	if f.GetName() != "湯のみ" || f.GetShopName() != "うつわ屋" || f.GetMinPriceYen() != 3000 || f.GetImageUrl() != "https://img/1" || !f.GetInStock() || !f.GetAvailable() {
		t.Fatalf("got %v", f)
	}
	if n := len(favorites(m.env, other).GetFavorites()); n != 0 {
		t.Fatalf("ほかの会員に %d 件見えています", n)
	}
	for id, want := range map[string]bool{p.GetProductId(): true, draft.GetProductId(): false} {
		r, err := me.GetFavorite(t.Context(), connect.NewRequest(&customerv1.GetFavoriteRequest{ProductId: id}))
		if err != nil || r.Msg.GetFavorite() != want {
			t.Fatalf("got %v %v, want %v", r, err, want)
		}
	}
	for _, id := range []string{draft.GetProductId(), uuid.NewV7().String(), "x"} {
		wantCode(t, "買えない商品", add(m.env, me, id), connect.CodeNotFound)
	}

	// 店舗が休むと、残るが開けない。
	m.publish(&sellerv1.ShopSuspended{Revision: 2})
	if f := favorites(m.env, me).GetFavorites()[0]; f.GetAvailable() {
		t.Fatalf("got %v", f)
	}
	for _, c := range []customerv1connect.CustomerServiceClient{other, me, me} {
		if _, err := c.RemoveFavorite(t.Context(), connect.NewRequest(&customerv1.RemoveFavoriteRequest{ProductId: p.GetProductId()})); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(favorites(m.env, me).GetFavorites()); n != 0 {
		t.Fatalf("%d 件残っています", n)
	}
	for _, kind := range []authn.Kind{authn.KindGuest, authn.KindSeller, authn.KindStaff, authn.KindService} {
		wantCode(t, string(kind), add(m.env, m.as(kind, "m1"), p.GetProductId()), connect.CodePermissionDenied)
	}
}

func TestFavoriteLimit(t *testing.T) {
	m := newMall(t)
	me := m.as(authn.KindMember, "m1")
	p := item(1000)
	m.publish(p)
	if _, err := m.app.DB.Exec(t.Context(), `INSERT INTO favorites (member, product_id, price_yen) SELECT 'm1', gen_random_uuid(), 1 FROM generate_series(1, 200)`); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "201件目", add(m.env, me, p.GetProductId()), connect.CodeFailedPrecondition)
}

func TestPriceDrop(t *testing.T) {
	m := newMall(t)
	p := item(3000)
	m.publish(p)
	for i := range 2 {
		if err := add(m.env, m.as(authn.KindMember, fmt.Sprintf("m%d", i+1)), p.GetProductId()); err != nil {
			t.Fatal(err)
		}
	}
	quiet := m.as(authn.KindMember, "m2")
	if _, err := quiet.SetFavoriteNotice(t.Context(), connect.NewRequest(&customerv1.SetFavoriteNoticeRequest{})); err != nil {
		t.Fatal(err)
	}
	if favorites(m.env, quiet).GetNotice() {
		t.Fatal("知らせが止まっていません")
	}
	change := func(revision, price int64) {
		t.Helper()
		next := proto.CloneOf(p)
		next.Revision, next.Skus[0].PriceYen = revision, price
		m.publish(next)
	}
	const kind = "FavoritePriceDropped"
	change(2, 3500)
	m.want(kind)
	change(4, 2500)
	m.want(kind, "m1")
	change(3, 1000) // 前の版が後から届いた
	change(5, 2800) // 知らせた価格よりは高い
	change(6, 2500)
	m.want(kind, "m1")
	if _, err := quiet.SetFavoriteNotice(t.Context(), connect.NewRequest(&customerv1.SetFavoriteNoticeRequest{Notice: true})); err != nil {
		t.Fatal(err)
	}
	change(7, 2000)
	m.want(kind, "m1", "m1", "m2")
}

func TestRestock(t *testing.T) {
	m := newMall(t)
	p := item(3000)
	sku := p.GetSkus()[0].GetId()
	m.publish(p)
	if err := add(m.env, m.as(authn.KindMember, "m1"), p.GetProductId()); err != nil {
		t.Fatal(err)
	}
	const kind = "FavoriteRestocked"
	at := func(d time.Duration) { m.now = time.Now().Add(d) }
	at(time.Minute)
	m.stock(sku, 0, 1)
	m.want(kind)
	at(time.Hour)
	m.stock(sku, 5, 2)
	m.want(kind, "m1")
	m.stock(sku, 4, 3)
	m.want(kind, "m1")

	// 支払いを待つ注文の引当が戻っただけでは、知らせない。
	at(48 * time.Hour)
	m.stock(sku, 0, 4)
	at(48*time.Hour + 15*time.Minute)
	m.stock(sku, 1, 5)
	m.want(kind, "m1")
	// 売り切れの間に別の動きがあっても、売り切れた時刻は変わらない。
	at(50 * time.Hour)
	m.stock(sku, 0, 6)
	at(50*time.Hour + 20*time.Minute)
	m.stock(sku, 0, 7)
	at(50*time.Hour + 40*time.Minute)
	m.stock(sku, 3, 8)
	m.want(kind, "m1", "m1")
	// すぐに売り切れてまた入荷しても、1日に1回だけ知らせる。
	at(51 * time.Hour)
	m.stock(sku, 0, 9)
	at(60 * time.Hour)
	m.stock(sku, 3, 10)
	m.want(kind, "m1", "m1")
}
