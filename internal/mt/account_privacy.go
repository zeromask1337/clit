package mt

import (
	"context"
	"errors"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

// These constructors have no fields. Only expose the named settings.
var accountPrivacyKeys = map[string]tg.InputPrivacyKeyClass{
	"last-seen":        &tg.InputPrivacyKeyStatusTimestamp{},
	"invites":          &tg.InputPrivacyKeyChatInvite{},
	"calls":            &tg.InputPrivacyKeyPhoneCall{},
	"calls-p2p":        &tg.InputPrivacyKeyPhoneP2P{},
	"forwards":         &tg.InputPrivacyKeyForwards{},
	"profile-photo":    &tg.InputPrivacyKeyProfilePhoto{},
	"phone-number":     &tg.InputPrivacyKeyPhoneNumber{},
	"added-by-phone":   &tg.InputPrivacyKeyAddedByPhone{},
	"voice-messages":   &tg.InputPrivacyKeyVoiceMessages{},
	"about":            &tg.InputPrivacyKeyAbout{},
	"birthday":         &tg.InputPrivacyKeyBirthday{},
	"gifts-auto-save":  &tg.InputPrivacyKeyStarGiftsAutoSave{},
	"no-paid-messages": &tg.InputPrivacyKeyNoPaidMessages{},
	"saved-music":      &tg.InputPrivacyKeySavedMusic{},
}

func (c *Client) GetPrivacy(ctx context.Context, key string) (*runner.PrivacySetting, error) {
	k := accountPrivacyKeys[key]
	if k == nil {
		return nil, errors.New("unknown privacy key")
	}
	list, err := c.api.AccountGetPrivacy(ctx, k)
	return accountPrivacyResult(key, list, err)
}

func (c *Client) SetPrivacy(ctx context.Context, key, rule string) (*runner.PrivacySetting, error) {
	k := accountPrivacyKeys[key]
	if k == nil {
		return nil, errors.New("unknown privacy key")
	}
	var value tg.InputPrivacyRuleClass
	switch rule {
	case "everyone":
		value = &tg.InputPrivacyValueAllowAll{}
	case "contacts":
		value = &tg.InputPrivacyValueAllowContacts{}
	case "nobody":
		value = &tg.InputPrivacyValueDisallowAll{}
	default:
		return nil, errors.New("unknown privacy rule")
	}
	list, err := c.api.AccountSetPrivacy(ctx, &tg.AccountSetPrivacyRequest{
		Key: k, Rules: []tg.InputPrivacyRuleClass{value},
	})
	return accountPrivacyResult(key, list, err)
}

func accountPrivacyResult(key string, list *tg.AccountPrivacyRules, err error) (*runner.PrivacySetting, error) {
	if err != nil {
		return nil, accountRPCError(err)
	}
	// Rule order matters. Do not copy the full Users or Chats vectors.
	setting := &runner.PrivacySetting{Key: key, Rules: make([]runner.PrivacyRule, 0, len(list.Rules))}
	for _, raw := range list.Rules {
		var rule runner.PrivacyRule
		switch v := raw.(type) {
		case *tg.PrivacyValueAllowAll:
			rule.Type = "allow_all"
		case *tg.PrivacyValueDisallowAll:
			rule.Type = "disallow_all"
		case *tg.PrivacyValueAllowContacts:
			rule.Type = "allow_contacts"
		case *tg.PrivacyValueDisallowContacts:
			rule.Type = "disallow_contacts"
		case *tg.PrivacyValueAllowUsers:
			rule.Type, rule.Users = "allow_users", v.Users
		case *tg.PrivacyValueDisallowUsers:
			rule.Type, rule.Users = "disallow_users", v.Users
		case *tg.PrivacyValueAllowChatParticipants:
			rule.Type, rule.Chats = "allow_chat_participants", v.Chats
		case *tg.PrivacyValueDisallowChatParticipants:
			rule.Type, rule.Chats = "disallow_chat_participants", v.Chats
		case *tg.PrivacyValueAllowCloseFriends:
			rule.Type = "allow_close_friends"
		case *tg.PrivacyValueAllowPremium:
			rule.Type = "allow_premium"
		case *tg.PrivacyValueAllowBots:
			rule.Type = "allow_bots"
		case *tg.PrivacyValueDisallowBots:
			rule.Type = "disallow_bots"
		default:
			return nil, errors.New("unsupported privacy rule")
		}
		setting.Rules = append(setting.Rules, rule)
	}
	return setting, nil
}
