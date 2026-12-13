package mt

import (
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
)

func TestReassignedUsername(t *testing.T) {
	owner := int64(41)
	api := tg.NewClient(fakeRPC(func(in bin.Encoder, out bin.Decoder) error {
		q, ok := in.(*tg.ContactsResolveUsernameRequest)
		if !ok || q.Username != "Example" {
			t.Fatalf("unexpected lookup %T", in)
		}
		result := out.(*tg.ContactsResolvedPeer)
		result.Peer = &tg.PeerUser{UserID: owner}
		result.Users = []tg.UserClass{&tg.User{ID: owner, Username: "Example", AccessHash: owner + 100}}
		return nil
	}))
	c := &Client{api: api, peers: peers.Options{}.Build(api)}
	for _, id := range []int64{41, 52} {
		owner = id
		p, err := c.Resolve(t.Context(), "@Example")
		if err != nil || p.ID != id || p.Hash != id+100 {
			t.Fatalf("expected current owner %d, got %d (%v)", id, p.ID, err)
		}
	}
	p, err := c.Resolve(t.Context(), "52")
	if err != nil || p.ID != 52 || p.Hash != 152 {
		t.Fatalf("fresh signed ID was not cached: %d (%v)", p.ID, err)
	}
}
