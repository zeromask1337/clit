package runner

import (
	"testing"
	"time"
)

// IPC bypasses pflag. A valid command with an option from another group
// must be rejected before the daemon reaches a Telegram method.
func TestCrossGroupOptions(t *testing.T) {
	requests := []Request{
		{Op: "forum enable", Target: "@Team", InboxOptions: InboxOptions{Filter: "video"}},
		{Op: "story list", Target: "@Alice", MessagingOptions: MessagingOptions{Schedule: "later"}},
		{Op: "group member", Target: "@Team", User: "@Alice", MediaOptions: MediaOptions{MediaSpoiler: true}},
		{Op: "channel inspect", Target: "@Team", AccountOptions: AccountOptions{Username: "Example"}},
		{Op: "account show", ChannelsOptions: ChannelsOptions{ChannelUsername: "Example"}},
		{Op: "watch", Target: "@Team", ForumsOptions: ForumsOptions{TopicIcon: "1"}},
		{Op: "folder list", GroupsOptions: GroupsOptions{InviteLink: "t.me/+example"}},
		{Op: "media photo", Target: "me", File: "/tmp/example.jpg", PlatformOptions: PlatformOptions{StoryID: 1}},
		{Op: "sandbox create", Target: "@ExampleBot", Text: "ignored"},
		{Op: "sandbox send", Target: "@ExampleBot", Group: "-73", Text: "test", ReplyTo: 42},
		{Op: "sandbox send", Target: "@ExampleBot", Group: "-73", Text: "test", MessagingOptions: MessagingOptions{Schedule: "later"}},
	}
	for _, r := range requests {
		r.Limit, r.Timeout = 10, time.Second
		result := Execute(t.Context(), nil, nil, r)
		if result.OK || result.Step != "validate" || result.Error == "" {
			t.Errorf("%s reached execution with unrelated options", r.Op)
		}
	}
}
