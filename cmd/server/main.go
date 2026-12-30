// server は customer を起動する。
package main

import (
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1/customerv1connect"
	"github.com/tsutsumi389/nakamise-service-kit/app"
	"github.com/tsutsumi389/nakamise-service-kit/config"
	"github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-customer/db"
	"github.com/tsutsumi389/nakamise-customer/internal/address"
	"github.com/tsutsumi389/nakamise-customer/internal/favorite"
)

func main() {
	app.Main("customer", db.Migrations(), func(a *app.App) error {
		soldOutFor, err := time.ParseDuration(config.Get("RESTOCK_AFTER", "30m"))
		if err != nil || soldOutFor < 0 {
			return fmt.Errorf("RESTOCK_AFTER が正しくありません: %q", config.Get("RESTOCK_AFTER", ""))
		}
		return setup(a, soldOutFor)
	})
}

// handler は、住所帳とお気に入りを合わせて CustomerService にする。
type handler struct {
	*address.Handler
	*favoriteHandler
}

// 埋め込む2つの名前が重ならないようにする。
type favoriteHandler = favorite.Handler

// setup はAPIとイベントの処理を組み立てる。
func setup(a *app.App, soldOutFor time.Duration) error {
	h := handler{&address.Handler{DB: a.DB}, &favorite.Handler{DB: a.DB}}
	a.Server.Handle(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return customerv1connect.NewCustomerServiceHandler(h, opts...)
	})
	sub := event.NewSubscriber(a.Name, a.DB, a.JS, a.Log)
	(&favorite.Watcher{Outbox: event.NewOutbox(a.Name), SoldOutFor: soldOutFor}).Subscribe(sub)
	a.Go(sub.Run)
	return nil
}
