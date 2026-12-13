package mt

import (
	"context"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

func starsAmount(raw tg.StarsAmountClass) (*runner.StarsAmount, error) {
	amount, ok := raw.(*tg.StarsAmount)
	if !ok || amount.Nanos < -999999999 || amount.Nanos > 999999999 {
		return nil, runner.PlatformError("unexpected Telegram Stars amount")
	}
	return &runner.StarsAmount{Units: amount.Amount, Nanos: amount.Nanos}, nil
}

func (c *Client) StarsBalance(ctx context.Context) (*runner.StarsAmount, error) {
	status, err := c.api.PaymentsGetStarsStatus(ctx, &tg.PaymentsGetStarsStatusRequest{Peer: &tg.InputPeerSelf{}})
	if err != nil {
		return nil, err
	}
	// The status response may include unrelated history and subscriptions.
	return starsAmount(status.Balance)
}

func starsCounterparty(raw tg.StarsTransactionPeerClass) (string, int64) {
	switch p := raw.(type) {
	case *tg.StarsTransactionPeer:
		return "peer", peerID(p.Peer)
	case *tg.StarsTransactionPeerAppStore:
		return "app_store", 0
	case *tg.StarsTransactionPeerPlayMarket:
		return "play_market", 0
	case *tg.StarsTransactionPeerPremiumBot:
		return "premium_bot", 0
	case *tg.StarsTransactionPeerFragment:
		return "fragment", 0
	case *tg.StarsTransactionPeerAds:
		return "ads", 0
	case *tg.StarsTransactionPeerAPI:
		return "api", 0
	}
	return "unknown", 0
}

func (c *Client) StarsHistory(ctx context.Context, direction, cursor string, limit int) ([]runner.StarsTransaction, string, error) {
	page, err := c.api.PaymentsGetStarsTransactions(ctx, &tg.PaymentsGetStarsTransactionsRequest{
		Peer: &tg.InputPeerSelf{}, Offset: cursor, Limit: limit,
		Inbound: direction == "inbound", Outbound: direction == "outbound",
	})
	if err != nil {
		return nil, "", err
	}
	items := make([]runner.StarsTransaction, 0, limit)
	for _, raw := range page.History {
		amount, err := starsAmount(raw.Amount)
		if err != nil {
			return nil, "", err
		}
		kind, id := starsCounterparty(raw.Peer)
		items = append(items, runner.StarsTransaction{
			ID: raw.ID, Date: raw.Date, Amount: *amount, Counterparty: kind, Peer: id, Title: raw.Title,
			Refund: raw.Refund, Pending: raw.Pending, Failed: raw.Failed, Gift: raw.Gift, Reaction: raw.Reaction,
		})
		if len(items) == limit {
			break
		}
	}
	return items, page.NextOffset, nil
}
