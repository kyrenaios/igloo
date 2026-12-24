// Package backend defines what the app needs from a messaging account.
package backend

import (
	"context"
	"errors"
	"time"

	"igloo/internal/model"
)

type Outgoing struct {
	OTID    string
	Text    string
	ReplyTo string // message ID
}

type Media struct {
	OTID       string
	ReplyTo    string
	Name       string
	MIME       string
	Data       []byte
	Voice      bool
	DurationMS int
	Waveform   []float64 // 0 to 1
}

type Sent struct {
	ID   string
	Time time.Time
	// ChatID is set when sending created the chat.
	ChatID string
}

type Page struct {
	Messages []model.Message // oldest first
	Cursor   string
	More     bool
}

type Backend interface {
	// Connect loads the chat list or resumes, then keeps receiving events until ctx ends.
	Connect(ctx context.Context) error
	Close()
	Events() <-chan Event

	OpenChat(ctx context.Context, chat model.Chat) (model.Chat, Page, error)
	History(ctx context.Context, chat model.Chat) (Page, error)
	MoreChats(ctx context.Context) (chats []model.Chat, more bool, err error)

	SendText(ctx context.Context, chat model.Chat, out Outgoing) (Sent, error)
	SendMedia(ctx context.Context, chat model.Chat, m Media) (Sent, error)
	Stickers(ctx context.Context) ([]model.StickerPack, error)
	SendSticker(ctx context.Context, chat model.Chat, stickerID, replyTo, otid string) (Sent, error)
	Edit(ctx context.Context, chat model.Chat, messageID, text string) error
	Unsend(ctx context.Context, chat model.Chat, messageID string) error
	React(ctx context.Context, chat model.Chat, messageID, emoji string, remove bool) error
	MarkRead(ctx context.Context, chat model.Chat, messageID string, at time.Time) error
	SetTyping(ctx context.Context, chat model.Chat, typing bool) error
	EnableTyping(on bool)

	AcceptRequest(ctx context.Context, chat model.Chat) error
	DeleteChat(ctx context.Context, chat model.Chat) error
	LeaveGroup(ctx context.Context, chat model.Chat) error
	Mute(ctx context.Context, chat model.Chat, muted bool) error
	Pin(ctx context.Context, chat model.Chat, pinned bool) error
	Rename(ctx context.Context, chat model.Chat, title string) error
	SetPhoto(ctx context.Context, chat model.Chat, data []byte) error // nil removes it
	AddMember(ctx context.Context, chat model.Chat, user model.User) error
	RemoveMember(ctx context.Context, chat model.Chat, user model.User) error
	Block(ctx context.Context, user model.User, blocked bool) error

	Search(ctx context.Context, query string) ([]model.User, error)
	StartDM(ctx context.Context, user model.User) (model.Chat, error)
	CreateGroup(ctx context.Context, users []model.User) (model.Chat, error)

	// ResolveShare finds the actual media behind a shared post, reel or story.
	ResolveShare(ctx context.Context, a model.Attachment) (url string, kind model.Kind, err error)
	FetchMedia(ctx context.Context, url string) ([]byte, error)

	// RequestStats reports how much of the hourly request cap is used.
	RequestStats() (used, limit int)
}

// ErrStopped is returned for every request after the safety stop triggered.
var ErrStopped = errors.New("stopped to protect your account")

type State int

const (
	StateConnecting State = iota
	StateConnected
	StateReconnecting
	StateStopped // needs the user; never reconnects by itself
)

type Event interface{ event() }

type (
	StateChanged struct {
		State  State
		Detail string
		URL    string // page to open to fix the problem
	}
	Self struct{ User model.User }
	// ChatList is a fresh snapshot of the first inbox page: cached history may have gaps.
	ChatList struct {
		Chats []model.Chat
		More  bool
	}
	ChatUpdated  struct{ Chat model.Chat }
	ChatPatched  struct{ Patch Patch }
	ChatRemoved  struct{ ChatID string }
	MessageAdded struct {
		Message    model.Message
		SenderUser *model.User
	}
	MessageEdited struct {
		ChatID, MessageID, Text string
	}
	MessageRemoved struct{ ChatID, MessageID string }
	ReactionSet    struct {
		ChatID, MessageID string
		Reaction          model.Reaction // an empty emoji removes the user's reaction
	}
	ReadUpTo struct {
		ChatID string
		UserID int64
		Time   time.Time
	}
	Typing struct {
		LongChatID string
		UserIGID   string
		On         bool
	}
	// Checkpoint marks that everything before it is delivered. Commit must run
	// once those events are stored, so a crash replays instead of losing them.
	Checkpoint struct{ Commit func() }
	// Notice is a message for the user that isn't tied to one of their actions.
	Notice struct{ Text string }
)

// Patch changes the non-nil fields of a chat.
type Patch struct {
	ChatID       string
	Title        *string
	AvatarURL    *string
	Folder       *string
	Muted        *bool
	Pinned       *bool
	Unread       *bool
	AddMembers   []model.User
	RemoveMember int64
}

func (StateChanged) event()   {}
func (Self) event()           {}
func (ChatList) event()       {}
func (ChatUpdated) event()    {}
func (ChatPatched) event()    {}
func (ChatRemoved) event()    {}
func (MessageAdded) event()   {}
func (MessageEdited) event()  {}
func (MessageRemoved) event() {}
func (ReactionSet) event()    {}
func (ReadUpTo) event()       {}
func (Typing) event()         {}
func (Checkpoint) event()     {}
func (Notice) event()         {}
