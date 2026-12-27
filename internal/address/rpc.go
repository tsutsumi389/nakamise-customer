package address

import (
	"context"
	"errors"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	customerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1"
	"github.com/tsutsumi389/nakamise-service-kit/authn"
	"github.com/tsutsumi389/nakamise-service-kit/postgres"
	"google.golang.org/protobuf/proto"

	"github.com/tsutsumi389/nakamise-customer/internal/store"
)

// Handler は CustomerService の実装。
type Handler struct{ DB *pgxpool.Pool }

// member は、呼び出した会員のIDを返す。
func member(ctx context.Context) (string, error) {
	if err := authn.RequireKind(ctx, authn.KindMember); err != nil {
		return "", err
	}
	p, _ := authn.FromContext(ctx)
	return p.Subject, nil
}

func (h *Handler) ListAddresses(ctx context.Context, _ *connect.Request[customerv1.ListAddressesRequest]) (*connect.Response[customerv1.ListAddressesResponse], error) {
	me, err := member(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := store.New(h.DB).ListAddresses(ctx, me)
	if err != nil {
		return nil, err
	}
	res := &customerv1.ListAddressesResponse{}
	for _, r := range rows {
		res.Addresses = append(res.Addresses, toProto(r))
	}
	return connect.NewResponse(res), nil
}

func (h *Handler) CreateAddress(ctx context.Context, req *connect.Request[customerv1.CreateAddressRequest]) (*connect.Response[customerv1.CreateAddressResponse], error) {
	c, err := clean(req.Msg.GetContent())
	if err != nil {
		return nil, err
	}
	key := req.Msg.GetIdempotencyKey()
	if !between(key, 1, 100) {
		return nil, invalid("idempotency_key は1から100文字です")
	}
	var saved store.Address
	err = h.change(ctx, func(q *store.Queries, me string) error {
		saved, err = q.FindByKey(ctx, store.FindByKeyParams{Member: me, IdempotencyKey: key})
		if err == nil {
			if !proto.Equal(toProto(saved).GetContent(), c) {
				return connect.NewError(connect.CodeAlreadyExists, errors.New("同じ idempotency_key が別の内容で使われています"))
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		n, err := q.CountAddresses(ctx, me)
		if err != nil {
			return err
		}
		if n >= maxAddresses {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("住所は20件まで登録できます。使わない住所を消してください"))
		}
		first := n == 0
		if req.Msg.GetMakeDefault() && !first {
			if err := q.ClearDefault(ctx, me); err != nil {
				return err
			}
		}
		saved, err = q.InsertAddress(ctx, store.InsertAddressParams{
			ID: uuid.NewV7().String(), Member: me, IdempotencyKey: key, RecipientName: c.GetRecipientName(), PostalCode: c.GetPostalCode(),
			Prefecture: c.GetPrefecture(), AddressLine1: c.GetAddressLine1(), AddressLine2: c.GetAddressLine2(), PhoneNumber: c.GetPhoneNumber(),
			IsDefault: first || req.Msg.GetMakeDefault(),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&customerv1.CreateAddressResponse{Address: toProto(saved)}), nil
}

func (h *Handler) UpdateAddress(ctx context.Context, req *connect.Request[customerv1.UpdateAddressRequest]) (*connect.Response[customerv1.UpdateAddressResponse], error) {
	c, err := clean(req.Msg.GetContent())
	if err != nil {
		return nil, err
	}
	id, err := parseID(req.Msg.GetAddressId())
	if err != nil {
		return nil, err
	}
	me, err := member(ctx)
	if err != nil {
		return nil, err
	}
	saved, err := store.New(h.DB).UpdateAddress(ctx, store.UpdateAddressParams{
		Member: me, ID: id, RecipientName: c.GetRecipientName(), PostalCode: c.GetPostalCode(), Prefecture: c.GetPrefecture(),
		AddressLine1: c.GetAddressLine1(), AddressLine2: c.GetAddressLine2(), PhoneNumber: c.GetPhoneNumber(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&customerv1.UpdateAddressResponse{Address: toProto(saved)}), nil
}

func (h *Handler) DeleteAddress(ctx context.Context, req *connect.Request[customerv1.DeleteAddressRequest]) (*connect.Response[customerv1.DeleteAddressResponse], error) {
	id, err := parseID(req.Msg.GetAddressId())
	if err != nil {
		return nil, err
	}
	if err := h.change(ctx, func(q *store.Queries, me string) error {
		if err := q.DeleteAddress(ctx, store.DeleteAddressParams{Member: me, ID: id}); err != nil {
			return err
		}
		return q.EnsureDefault(ctx, me)
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&customerv1.DeleteAddressResponse{}), nil
}

func (h *Handler) SetDefaultAddress(ctx context.Context, req *connect.Request[customerv1.SetDefaultAddressRequest]) (*connect.Response[customerv1.SetDefaultAddressResponse], error) {
	id, err := parseID(req.Msg.GetAddressId())
	if err != nil {
		return nil, err
	}
	if err := h.change(ctx, func(q *store.Queries, me string) error {
		if err := q.ClearDefault(ctx, me); err != nil {
			return err
		}
		n, err := q.SetDefault(ctx, store.SetDefaultParams{Member: me, ID: id})
		if err == nil && n == 0 {
			return notFound()
		}
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&customerv1.SetDefaultAddressResponse{}), nil
}

// change は、呼び出した会員の住所帳を占有して変える。
func (h *Handler) change(ctx context.Context, fn func(q *store.Queries, me string) error) error {
	me, err := member(ctx)
	if err != nil {
		return err
	}
	return postgres.InTx(ctx, h.DB, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockMember(ctx, me); err != nil {
			return err
		}
		return fn(q, me)
	})
}

func parseID(id string) (string, error) {
	if _, err := uuid.Parse(id); err != nil {
		return "", notFound()
	}
	return id, nil
}

func toProto(r store.Address) *customerv1.Address {
	return &customerv1.Address{Id: r.ID, IsDefault: r.IsDefault, Content: &customerv1.AddressContent{
		RecipientName: r.RecipientName, PostalCode: r.PostalCode, Prefecture: r.Prefecture,
		AddressLine1: r.AddressLine1, AddressLine2: r.AddressLine2, PhoneNumber: r.PhoneNumber,
	}}
}
