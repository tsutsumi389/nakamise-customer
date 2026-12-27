// Package address は、会員の住所帳を扱う。
package address

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	customerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1"
)

const maxAddresses = 20

var (
	postalCode  = regexp.MustCompile(`^[0-9]{7}$`)
	phoneNumber = regexp.MustCompile(`^0[0-9]{9,10}$`)
	prefectures = strings.Fields(`北海道 青森県 岩手県 宮城県 秋田県 山形県 福島県 茨城県 栃木県 群馬県 埼玉県 千葉県 東京都 神奈川県
		新潟県 富山県 石川県 福井県 山梨県 長野県 岐阜県 静岡県 愛知県 三重県 滋賀県 京都府 大阪府 兵庫県 奈良県 和歌山県
		鳥取県 島根県 岡山県 広島県 山口県 徳島県 香川県 愛媛県 高知県 福岡県 佐賀県 長崎県 熊本県 大分県 宮崎県 鹿児島県 沖縄県`)
)

// clean は、前後の空白を除き、発送できる形かを確かめる。決まりは order の届け先と同じ。
func clean(c *customerv1.AddressContent) (*customerv1.AddressContent, error) {
	c = &customerv1.AddressContent{
		RecipientName: strings.TrimSpace(c.GetRecipientName()), PostalCode: strings.TrimSpace(c.GetPostalCode()),
		Prefecture: strings.TrimSpace(c.GetPrefecture()), AddressLine1: strings.TrimSpace(c.GetAddressLine1()),
		AddressLine2: strings.TrimSpace(c.GetAddressLine2()), PhoneNumber: strings.TrimSpace(c.GetPhoneNumber()),
	}
	if !slices.Contains(prefectures, c.GetPrefecture()) || !postalCode.MatchString(c.GetPostalCode()) || !phoneNumber.MatchString(c.GetPhoneNumber()) ||
		!between(c.GetRecipientName(), 1, 60) || !between(c.GetAddressLine1(), 1, 200) || !between(c.GetAddressLine2(), 0, 200) {
		return nil, invalid("住所を正しく入力してください")
	}
	return c, nil
}

func between(s string, lo, hi int) bool {
	n := utf8.RuneCountInString(s)
	return lo <= n && n <= hi
}

func invalid(message string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(message))
}

func notFound() error {
	return connect.NewError(connect.CodeNotFound, errors.New("住所が見つかりません"))
}
