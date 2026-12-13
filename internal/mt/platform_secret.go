package mt

import (
	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

// Never retain the TL object, which can include key exchange data. An
// encrypted message is a different update and never enters this path.
func observeSecretRequest(bus *runner.Events, account int64, chat tg.EncryptedChatClass) {
	if bus == nil || chat == nil || account <= 0 || chat.GetID() == 0 {
		return
	}
	item := runner.SecretChatRequest{ID: chat.GetID()}
	if v, ok := chat.(*tg.EncryptedChatRequested); ok && v.ParticipantID == account && v.AdminID != account {
		item.From, item.Date = v.AdminID, v.Date
	}
	bus.ObserveSecretRequest(item)
}
