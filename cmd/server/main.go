// server は customer を起動する。
package main

import (
	"net/http"

	"connectrpc.com/connect"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1/customerv1connect"
	"github.com/tsutsumi389/nakamise-service-kit/app"

	"github.com/tsutsumi389/nakamise-customer/db"
	"github.com/tsutsumi389/nakamise-customer/internal/address"
)

func main() {
	app.Main("customer", db.Migrations(), setup)
}

// setup はAPIを組み立てる。
func setup(a *app.App) error {
	a.Server.Handle(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return customerv1connect.NewCustomerServiceHandler(&address.Handler{DB: a.DB}, opts...)
	})
	return nil
}
