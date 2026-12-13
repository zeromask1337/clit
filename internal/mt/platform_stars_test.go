package mt

import (
	"encoding/json"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func TestPlatformStarsOwnAccountOnly(t *testing.T) {
	var direction string
	c := fakeClient(nil, func(in bin.Encoder, out bin.Decoder) error {
		status := out.(*tg.PaymentsStarsStatus)
		status.Users = []tg.UserClass{&tg.User{ID: 73, AccessHash: platformTestHash, Phone: "sensitive"}}
		status.SubscriptionsNextOffset = "sensitive"
		switch q := in.(type) {
		case *tg.PaymentsGetStarsStatusRequest:
			if _, self := q.Peer.(*tg.InputPeerSelf); !self || q.Ton {
				t.Fatal(q)
			}
			status.Balance = &tg.StarsAmount{Amount: 9007199254740993, Nanos: 7}
			status.History = []tg.StarsTransaction{{ID: "sensitive"}}
			status.NextOffset = "sensitive"
		case *tg.PaymentsGetStarsTransactionsRequest:
			if _, self := q.Peer.(*tg.InputPeerSelf); !self || q.Ton || q.Offset != "second" || q.Limit != 2 ||
				q.Inbound != (direction == "inbound") || q.Outbound != (direction == "outbound") {
				t.Fatal(q)
			}
			status.NextOffset = "third"
			status.History = []tg.StarsTransaction{
				{ID: "tx1", Date: 14, Amount: &tg.StarsAmount{Amount: -2, Nanos: -250000000},
					Peer: &tg.StarsTransactionPeer{Peer: &tg.PeerUser{UserID: 73}}, Title: "Product", Pending: true,
					BotPayload: []byte("sensitive"), TransactionURL: "sensitive", Description: "sensitive"},
				{ID: "tx2", Amount: &tg.StarsAmount{Amount: 3}, Peer: &tg.StarsTransactionPeerAppStore{}, Refund: true},
				{ID: "sensitive"},
			}
		default:
			t.Fatalf("unexpected payments RPC %T", in)
		}
		return nil
	})
	res := runner.Execute(t.Context(), c, nil, chatRequest("stars balance", ""))
	if !res.OK || res.Balance == nil || !strings.Contains(platformJSON(t, res), `"balance":{"units":"9007199254740993","nanos":7}`) {
		t.Fatal(res)
	}
	for _, direction = range []string{"", "inbound", "outbound"} {
		r := chatRequest("stars history", "")
		r.Cursor, r.Limit, r.StarsDirection = "second", 2, direction
		res = runner.Execute(t.Context(), c, nil, r)
		data := platformJSON(t, res)
		var decoded runner.Result
		if err := json.Unmarshal([]byte(data), &decoded); err != nil || !decoded.OK || decoded.NextCursor != "third" || len(decoded.Transactions) != 2 {
			t.Fatal(data, err)
		}
		a, b := decoded.Transactions[0], decoded.Transactions[1]
		if a.Amount.Units != -2 || a.Amount.Nanos != -250000000 || !a.Pending || a.Peer != 73 || a.ID != "tx1" ||
			a.Title != "Product" || !b.Refund || b.Counterparty != "app_store" {
			t.Fatal(data)
		}
	}
}

func TestPlatformStarsRejectsUnexpectedAmountsAndCursors(t *testing.T) {
	var amount tg.StarsAmountClass
	var cursor string
	c := fakeClient(nil, func(in bin.Encoder, out bin.Decoder) error {
		out.(*tg.PaymentsStarsStatus).Balance = amount
		out.(*tg.PaymentsStarsStatus).History = []tg.StarsTransaction{{ID: "1", Amount: amount}}
		out.(*tg.PaymentsStarsStatus).NextOffset = cursor
		return nil
	})
	for _, amount = range []tg.StarsAmountClass{nil, &tg.StarsTonAmount{Amount: 100}, &tg.StarsAmount{Nanos: 1000000000}} {
		for _, op := range []string{"stars balance", "stars history"} {
			if res := runner.Execute(t.Context(), c, nil, chatRequest(op, "")); res.OK || res.Balance != nil || res.Transactions != nil {
				t.Fatal(res)
			}
		}
	}
	amount, cursor = &tg.StarsAmount{}, "sensitive\x00"
	res := runner.Execute(t.Context(), c, nil, chatRequest("stars history", ""))
	if res.OK || res.NextCursor != "" {
		t.Fatal(res)
	}
	platformJSON(t, res)
	r := chatRequest("stars history", "")
	r.Cursor, cursor = "second", "second"
	if res := runner.Execute(t.Context(), c, nil, r); res.OK || res.NextCursor != "" {
		t.Fatal("returned a non-advancing cursor", res)
	}
}
