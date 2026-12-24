// Package messenger is the boundary between the messenger-neutral core
// (commands, outbox) and the adapters for Telegram, Discord and MAX.
package messenger

import (
	"context"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/notify"
)

// Caps describes what an adapter supports and how fast it may send.
type Caps struct {
	// Edit enables updates of keyed notifications through NotificationEditor.
	Edit bool
	// Threads is true when events can be routed to threads.
	Threads bool
	// Looks lists the message looks a chat can pick; empty or one item
	// means there is no look to choose.
	Looks []string
	// ButtonsPerRow is the most buttons a row of a reply can hold.
	ButtonsPerRow int
	// PerChatRate and GlobalRate are messages per second.
	PerChatRate, GlobalRate float64
	PerChatBurst            int
	// ForumOnlyThreads is true when a forum has no main chat: every
	// message there goes to a thread (Discord forum channels).
	ForumOnlyThreads bool
	// HiddenCommands is true when a command typed in a group is seen by
	// nobody but the bot (Discord slash commands), so it may carry a token.
	HiddenCommands bool
}

// MessageRef identifies a notification and its actual rendering format.
type MessageRef struct {
	ID, Format string
}

// NotificationEditor updates sent notifications, independently of command
// replies. ErrMessageNotFound asks the outbox to send a replacement.
type NotificationEditor interface {
	EditNotification(ctx context.Context, to Target, ref MessageRef, lang i18n.Lang, n notify.Notification) ([]notify.Attempt, error)
}

// Target is where a notification goes.
type Target struct {
	ChatID, ThreadID string
	// ReplyTo is the ID of the message Send replies to, "" for none. The
	// notification is still sent when that message no longer exists.
	ReplyTo string
}

// Choice is a button of a reply. Data is at most 64 bytes.
type Choice struct {
	Label, Data string
}

// Reply is a command answer. Text is the limited HTML of the locales
// (b, i, code, a); each adapter converts it to its own markup.
type Reply struct {
	Text    string
	Choices [][]Choice
}

// Command is a command a user sent in a chat.
type Command struct {
	Messenger, ChatID, ThreadID, UserID, ChatTitle string
	IsPrivate, IsForum                             bool
	Name                                           string
	Args                                           []string
	// Ref is adapter-private: the message to reply to.
	Ref any
}

// Press is a press of a reply button.
type Press struct {
	Messenger, ChatID, UserID, Data string
	IsPrivate, IsForum              bool
	// OriginUserID is who sent the command the pressed message answers
	// ("" when unknown); OriginAnonymous is set when it was sent by an
	// anonymous administrator, so nobody can be matched to it.
	OriginUserID    string
	OriginAnonymous bool
	// Ref is adapter-private: the message the button belongs to.
	Ref any
}

// Handler receives what users do in a messenger.
type Handler interface {
	HandleCommand(ctx context.Context, c Command)
	HandlePress(ctx context.Context, p Press)
}

// CommandInfo is a command shown in a messenger's command menu.
type CommandInfo struct {
	Name, Description string
}

// CommandLister is implemented by a Handler that has a command menu; an
// adapter that can show one asks for it in each supported language.
type CommandLister interface {
	Commands(lang i18n.Lang) []CommandInfo
}

// MemberChecker is implemented by an adapter that can tell whether a user
// is a member of a chat.
type MemberChecker interface {
	IsMember(ctx context.Context, chatID, userID string) (bool, error)
}

// Messenger is one messenger adapter.
type Messenger interface {
	Name() string
	Caps() Caps
	// Run receives updates and passes them to h until ctx is done.
	Run(ctx context.Context, h Handler) error
	Send(ctx context.Context, t Target, look string, lang i18n.Lang, n notify.Notification) ([]notify.Attempt, error)
	Reply(ctx context.Context, c Command, r Reply) (msgRef any, err error)
	Edit(ctx context.Context, p Press, r Reply) error
	Answer(ctx context.Context, p Press, text string, alert bool) error
	IsChatAdmin(ctx context.Context, chatID, userID string) (bool, error)
	CanManageThreads(ctx context.Context, chatID string) (bool, error)
	CreateThread(ctx context.Context, chatID, name string) (threadID string, err error)
	Health(ctx context.Context) error
}

// DirectMessenger is implemented by an adapter that can write to a user
// privately.
type DirectMessenger interface {
	// DirectChat returns the chat ID of the private chat with a user.
	DirectChat(ctx context.Context, userID string) (chatID string, err error)
	// DeleteCommand removes the message a command came in, where the
	// messenger keeps one (a token must not stay in the chat).
	DeleteCommand(ctx context.Context, c Command) error
}
