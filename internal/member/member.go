// Package member は、呼び出した会員を確かめる。
package member

import (
	"context"

	"github.com/tsutsumi389/nakamise-service-kit/authn"
)

// ID は、呼び出した会員のIDを返す。
func ID(ctx context.Context) (string, error) {
	if err := authn.RequireKind(ctx, authn.KindMember); err != nil {
		return "", err
	}
	p, _ := authn.FromContext(ctx)
	return p.Subject, nil
}
