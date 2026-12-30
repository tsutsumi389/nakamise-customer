package main

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	customerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1/customerv1connect"
	"github.com/tsutsumi389/nakamise-service-kit/app"
	"github.com/tsutsumi389/nakamise-service-kit/authn"
	"github.com/tsutsumi389/nakamise-service-kit/testkit"

	"github.com/tsutsumi389/nakamise-customer/db"
)

type env struct {
	*testing.T
	app *app.App
	url string
}

func start(t *testing.T) env {
	a, url := testkit.Serve(t, db.Migrations(), func(a *app.App) error { return setup(a, 30*time.Minute) })
	return env{t, a, url}
}

func (e env) as(kind authn.Kind, id string) customerv1connect.CustomerServiceClient {
	return customerv1connect.NewCustomerServiceClient(http.DefaultClient, e.url, testkit.As(authn.Principal{Subject: id, Kind: kind}))
}

func content(name string) *customerv1.AddressContent {
	return &customerv1.AddressContent{RecipientName: name, PostalCode: "1110032", Prefecture: "東京都", AddressLine1: "台東区浅草1-1", PhoneNumber: "0312345678"}
}

func create(e env, c customerv1connect.CustomerServiceClient, key string, makeDefault bool) (*customerv1.Address, error) {
	r, err := c.CreateAddress(e.Context(), connect.NewRequest(&customerv1.CreateAddressRequest{Content: content(key), MakeDefault: makeDefault, IdempotencyKey: key}))
	if err != nil {
		return nil, err
	}
	return r.Msg.GetAddress(), nil
}

// want は、住所帳の並びを宛名で確かめる。いつもの届け先は先頭だけ。
func want(e env, c customerv1connect.CustomerServiceClient, names ...string) {
	e.Helper()
	r, err := c.ListAddresses(e.Context(), connect.NewRequest(&customerv1.ListAddressesRequest{}))
	if err != nil {
		e.Fatal(err)
	}
	var got []string
	for i, a := range r.Msg.GetAddresses() {
		got = append(got, a.GetContent().GetRecipientName())
		if a.GetIsDefault() != (i == 0) {
			e.Fatalf("いつもの届け先が正しくありません: %v", r.Msg)
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(names) {
		e.Fatalf("got %v, want %v", got, names)
	}
}

func wantCode(t *testing.T, what string, err error, code connect.Code) {
	t.Helper()
	if err == nil || connect.CodeOf(err) != code {
		t.Fatalf("%s: got %v, want %v", what, err, code)
	}
}

func TestAddressBook(t *testing.T) {
	e := start(t)
	ctx, me := t.Context(), e.as(authn.KindMember, "m1")
	want(e, me)
	a, err := create(e, me, "a", false)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := create(e, me, "a", false); err != nil || again.GetId() != a.GetId() {
		t.Fatalf("got %v %v", again, err)
	}
	b, _ := create(e, me, "b", false)
	want(e, me, "a", "b")
	c, _ := create(e, me, "c", true)
	want(e, me, "c", "b", "a")

	if _, err := me.SetDefaultAddress(ctx, connect.NewRequest(&customerv1.SetDefaultAddressRequest{AddressId: b.GetId()})); err != nil {
		t.Fatal(err)
	}
	want(e, me, "b", "c", "a")
	if _, err := me.UpdateAddress(ctx, connect.NewRequest(&customerv1.UpdateAddressRequest{AddressId: a.GetId(), Content: content(" a2 ")})); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{b.GetId(), b.GetId()} {
		if _, err := me.DeleteAddress(ctx, connect.NewRequest(&customerv1.DeleteAddressRequest{AddressId: id})); err != nil {
			t.Fatal(err)
		}
	}
	want(e, me, "c", "a2")

	// ほかの会員からは見えず、変えることもできない。
	other := e.as(authn.KindMember, "m2")
	want(e, other)
	_, err = other.UpdateAddress(ctx, connect.NewRequest(&customerv1.UpdateAddressRequest{AddressId: c.GetId(), Content: content("x")}))
	wantCode(t, "他の人の住所の変更", err, connect.CodeNotFound)
	_, err = other.SetDefaultAddress(ctx, connect.NewRequest(&customerv1.SetDefaultAddressRequest{AddressId: c.GetId()}))
	wantCode(t, "他の人の住所の選択", err, connect.CodeNotFound)
	if _, err := other.DeleteAddress(ctx, connect.NewRequest(&customerv1.DeleteAddressRequest{AddressId: c.GetId()})); err != nil {
		t.Fatal(err)
	}
	want(e, me, "c", "a2")
}

func TestLimitUnderConcurrency(t *testing.T) {
	e := start(t)
	me := e.as(authn.KindMember, "m1")
	var wg sync.WaitGroup
	for i := range 25 {
		wg.Go(func() { _, _ = create(e, me, fmt.Sprint(i), i%2 == 0) })
	}
	wg.Wait()
	r, err := me.ListAddresses(t.Context(), connect.NewRequest(&customerv1.ListAddressesRequest{}))
	if err != nil || len(r.Msg.GetAddresses()) != 20 {
		t.Fatalf("got %d件 %v", len(r.Msg.GetAddresses()), err)
	}
	_, err = create(e, me, "more", false)
	wantCode(t, "21件目", err, connect.CodeFailedPrecondition)
}

func TestInvalid(t *testing.T) {
	e := start(t)
	me := e.as(authn.KindMember, "m1")
	for name, change := range map[string]func(*customerv1.AddressContent){
		"宛名なし":      func(c *customerv1.AddressContent) { c.RecipientName = " " },
		"郵便番号のハイフン": func(c *customerv1.AddressContent) { c.PostalCode = "111-0032" },
		"知らない都道府県":  func(c *customerv1.AddressContent) { c.Prefecture = "江戸" },
		"電話番号の形":    func(c *customerv1.AddressContent) { c.PhoneNumber = "123" },
	} {
		c := content("a")
		change(c)
		_, err := me.CreateAddress(t.Context(), connect.NewRequest(&customerv1.CreateAddressRequest{Content: c, IdempotencyKey: "k"}))
		wantCode(t, name, err, connect.CodeInvalidArgument)
	}
	for _, kind := range []authn.Kind{authn.KindGuest, authn.KindSeller, authn.KindStaff, authn.KindService} {
		_, err := create(e, e.as(kind, "m1"), "k", false)
		wantCode(t, string(kind), err, connect.CodePermissionDenied)
	}
}
