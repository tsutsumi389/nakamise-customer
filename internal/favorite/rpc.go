// Package favorite は、会員のお気に入りと、その再入荷と値下げの知らせのもとになるイベントを扱う。
package favorite

import (
	"context"
	"errors"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	customerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1"
	"github.com/tsutsumi389/nakamise-service-kit/postgres"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/tsutsumi389/nakamise-customer/internal/member"
	"github.com/tsutsumi389/nakamise-customer/internal/store"
)

const maxFavorites = 200

// Handler は CustomerService の、お気に入りの部分の実装。
type Handler struct{ DB *pgxpool.Pool }

func (h *Handler) ListFavorites(ctx context.Context, _ *connect.Request[customerv1.ListFavoritesRequest]) (*connect.Response[customerv1.ListFavoritesResponse], error) {
	me, err := member.ID(ctx)
	if err != nil {
		return nil, err
	}
	q := store.New(h.DB)
	rows, err := q.ListFavorites(ctx, me)
	if err != nil {
		return nil, err
	}
	notice, err := q.WantsNotice(ctx, me)
	if err != nil {
		return nil, err
	}
	res := &customerv1.ListFavoritesResponse{Notice: notice}
	for _, r := range rows {
		res.Favorites = append(res.Favorites, &customerv1.Favorite{
			ProductId: r.ProductID, ShopId: r.ShopID, ShopName: r.ShopName, Name: r.Name, ImageUrl: r.ImageUrl,
			MinPriceYen: r.MinPriceYen, MaxPriceYen: r.MaxPriceYen, InStock: r.InStock, Available: r.Available, AddedAt: timestamppb.New(r.AddedAt),
		})
	}
	return connect.NewResponse(res), nil
}

func (h *Handler) GetFavorite(ctx context.Context, req *connect.Request[customerv1.GetFavoriteRequest]) (*connect.Response[customerv1.GetFavoriteResponse], error) {
	me, id, err := target(ctx, req.Msg.GetProductId())
	if err != nil {
		return nil, err
	}
	has, err := store.New(h.DB).HasFavorite(ctx, store.HasFavoriteParams{Member: me, ProductID: id})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&customerv1.GetFavoriteResponse{Favorite: has}), nil
}

func (h *Handler) AddFavorite(ctx context.Context, req *connect.Request[customerv1.AddFavoriteRequest]) (*connect.Response[customerv1.AddFavoriteResponse], error) {
	me, id, err := target(ctx, req.Msg.GetProductId())
	if err != nil {
		return nil, err
	}
	if err := postgres.InTx(ctx, h.DB, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockMember(ctx, me); err != nil {
			return err
		}
		if has, err := q.HasFavorite(ctx, store.HasFavoriteParams{Member: me, ProductID: id}); err != nil || has {
			return err
		}
		n, err := q.CountFavorites(ctx, me)
		if err != nil {
			return err
		}
		if n >= maxFavorites {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("お気に入りは200件まで入れられます。使わないものを外してください"))
		}
		price, err := q.LockProductPrice(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound()
		}
		if err != nil {
			return err
		}
		return q.InsertFavorite(ctx, store.InsertFavoriteParams{Member: me, ProductID: id, PriceYen: price})
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&customerv1.AddFavoriteResponse{}), nil
}

func (h *Handler) RemoveFavorite(ctx context.Context, req *connect.Request[customerv1.RemoveFavoriteRequest]) (*connect.Response[customerv1.RemoveFavoriteResponse], error) {
	me, id, err := target(ctx, req.Msg.GetProductId())
	if err != nil {
		return nil, err
	}
	if err := store.New(h.DB).DeleteFavorite(ctx, store.DeleteFavoriteParams{Member: me, ProductID: id}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&customerv1.RemoveFavoriteResponse{}), nil
}

func (h *Handler) SetFavoriteNotice(ctx context.Context, req *connect.Request[customerv1.SetFavoriteNoticeRequest]) (*connect.Response[customerv1.SetFavoriteNoticeResponse], error) {
	me, err := member.ID(ctx)
	if err != nil {
		return nil, err
	}
	set := store.New(h.DB).StopNotice
	if req.Msg.GetNotice() {
		set = store.New(h.DB).StartNotice
	}
	if err := set(ctx, me); err != nil {
		return nil, err
	}
	return connect.NewResponse(&customerv1.SetFavoriteNoticeResponse{}), nil
}

// target は、呼び出した会員と、確かめた商品のIDを返す。
func target(ctx context.Context, productID string) (me, id string, err error) {
	if me, err = member.ID(ctx); err != nil {
		return "", "", err
	}
	if _, err := uuid.Parse(productID); err != nil {
		return "", "", notFound()
	}
	return me, productID, nil
}

func notFound() error {
	return connect.NewError(connect.CodeNotFound, errors.New("商品が見つかりません"))
}
