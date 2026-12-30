package favorite

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	catalogv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/catalog/v1"
	customerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1"
	inventoryv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/inventory/v1"
	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"
	"github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-customer/internal/store"
)

// restockInterval の間は、同じ商品の再入荷を同じ会員に2度知らせない。
const restockInterval = 24 * time.Hour

// Watcher は、商品、在庫、店舗の写しを作り、お気に入りの再入荷と値下げを見つける。
type Watcher struct {
	Outbox *event.Outbox
	// SoldOutFor より短い売り切れは、支払いを待つ注文の引当が戻っただけのことが多いので、再入荷とみなさない。
	SoldOutFor time.Duration
}

// Subscribe は、受けるイベントを登録する。届く順番が前後しても、番号の大きいほうだけが残る。
func (w *Watcher) Subscribe(s *event.Subscriber) {
	event.On(s, w.productChanged)
	event.On(s, w.stockChanged)

	rename := func(ctx context.Context, tx pgx.Tx, m event.Meta, name string, revision int64) error {
		return store.New(tx).SetShopName(ctx, store.SetShopNameParams{ShopID: m.ShopID, Name: name, NameRevision: revision})
	}
	active := func(ctx context.Context, tx pgx.Tx, m event.Meta, active bool, revision int64) error {
		return store.New(tx).SetShopActive(ctx, store.SetShopActiveParams{ShopID: m.ShopID, Active: active, Revision: revision})
	}
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *sellerv1.ShopApproved) error {
		if err := rename(ctx, tx, m, e.GetName(), e.GetRevision()); err != nil {
			return err
		}
		return active(ctx, tx, m, true, e.GetRevision())
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *sellerv1.ShopRenamed) error {
		return rename(ctx, tx, m, e.GetName(), e.GetRevision())
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *sellerv1.ShopSuspended) error {
		return active(ctx, tx, m, false, e.GetRevision())
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *sellerv1.ShopResumed) error {
		return active(ctx, tx, m, true, e.GetRevision())
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *sellerv1.ShopClosed) error {
		return active(ctx, tx, m, false, e.GetRevision())
	})
}

func (w *Watcher) productChanged(ctx context.Context, tx pgx.Tx, m event.Meta, e *catalogv1.ProductChanged) error {
	q, c := store.New(tx), e.GetContent()
	p := store.SaveProductParams{
		ID: e.GetProductId(), ShopID: m.ShopID, Revision: e.GetRevision(), Name: c.GetName(),
		Published: e.GetStatus() == catalogv1.ProductStatus_PRODUCT_STATUS_PUBLISHED,
	}
	if urls := c.GetImageUrls(); len(urls) > 0 {
		p.ImageUrl = urls[0]
	}
	for _, s := range e.GetSkus() {
		if s.GetActive() {
			if p.MinPriceYen == 0 || s.GetPriceYen() < p.MinPriceYen {
				p.MinPriceYen = s.GetPriceYen()
			}
			p.MaxPriceYen = max(p.MaxPriceYen, s.GetPriceYen())
		}
	}
	if n, err := q.SaveProduct(ctx, p); err != nil || n == 0 {
		return err
	}
	for _, s := range e.GetSkus() {
		if err := q.SaveSku(ctx, store.SaveSkuParams{ID: s.GetId(), ProductID: p.ID, Active: s.GetActive()}); err != nil {
			return err
		}
	}
	if p.MinPriceYen == 0 {
		return nil
	}
	rows, err := q.TakePriceDrops(ctx, store.TakePriceDropsParams{ProductID: p.ID, NewPriceYen: p.MinPriceYen})
	if err != nil {
		return err
	}
	for _, r := range rows {
		if !r.Notice {
			continue
		}
		if err := w.Outbox.Add(ctx, tx, m.ShopID, m.OccurredAt, &customerv1.FavoritePriceDropped{
			MemberSubject: r.Member, ProductId: p.ID, OldPriceYen: r.OldPriceYen, NewPriceYen: p.MinPriceYen,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (w *Watcher) stockChanged(ctx context.Context, tx pgx.Tx, m event.Meta, e *inventoryv1.StockChanged) error {
	q := store.New(tx)
	// 記録がないのは、一度も入荷していないとき。
	was, err := q.LockStock(ctx, e.GetSkuId())
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	n, err := q.SetStock(ctx, store.SetStockParams{SkuID: e.GetSkuId(), Available: e.GetAvailable(), Revision: e.GetRevision(), OccurredAt: m.OccurredAt})
	if err != nil || n == 0 || e.GetAvailable() <= 0 || was.Available > 0 {
		return err
	}
	if was.SoldOutAt.Valid && m.OccurredAt.Sub(was.SoldOutAt.Time) < w.SoldOutFor {
		return nil
	}
	rows, err := q.TakeRestocks(ctx, store.TakeRestocksParams{SkuID: e.GetSkuId(), OccurredAt: m.OccurredAt, NotifiedBefore: m.OccurredAt.Add(-restockInterval)})
	if err != nil {
		return err
	}
	for _, r := range rows {
		if err := w.Outbox.Add(ctx, tx, r.ShopID, m.OccurredAt, &customerv1.FavoriteRestocked{MemberSubject: r.Member, ProductId: r.ProductID, SkuId: e.GetSkuId()}); err != nil {
			return err
		}
	}
	return nil
}
