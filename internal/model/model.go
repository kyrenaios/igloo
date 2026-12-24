// Package model holds the types shared by the backends, the store and the UI.
package model

import (
	"slices"
	"strings"
	"time"
)

type User struct {
	ID        int64  `json:"id"` // messaging (interop) user ID
	IGID      string `json:"igid,omitempty"`
	Username  string `json:"username,omitempty"`
	Name      string `json:"name,omitempty"`
	AvatarURL string `json:"avatar,omitempty"`
}

func (u User) Display() string {
	switch {
	case u.Name != "":
		return u.Name
	case u.Username != "":
		return u.Username
	default:
		return "Unknown user"
	}
}

const (
	FolderInbox    = "INBOX"
	FolderRequests = "PENDING"
)

type Chat struct {
	ID        string    `json:"id"`      // short thread ID, used by most calls
	LongID    string    `json:"long_id"` // used by read receipts, unsend and typing events
	Key       int64     `json:"key"`     // user ID for DMs, thread ID for groups
	Group     bool      `json:"group,omitempty"`
	Title     string    `json:"title,omitempty"`
	AvatarURL string    `json:"avatar,omitempty"`
	Members   []User    `json:"members,omitempty"` // without the account's own user
	Admins    []string  `json:"admins,omitempty"`  // IGIDs
	Folder    string    `json:"folder,omitempty"`
	Muted     bool      `json:"muted,omitempty"`
	Pinned    bool      `json:"pinned,omitempty"`
	Unread    bool      `json:"unread,omitempty"`
	Snippet   string    `json:"snippet,omitempty"`
	Activity  time.Time `json:"activity"`

	// Reads maps a user ID to the time that user has read up to.
	Reads map[int64]time.Time `json:"reads,omitempty"`

	// Synced means the stored history is complete back to Cursor, so opening the chat needs no request.
	Synced bool   `json:"synced,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	More   bool   `json:"more,omitempty"`

	// Draft chats don't exist on the server until the first message is sent.
	Draft bool `json:"-"`
}

func (c *Chat) IsRequest() bool { return c.Folder == "PENDING" || c.Folder == "SPAM" }

func (c *Chat) DisplayTitle() string {
	if c.Title != "" {
		return c.Title
	}
	names := make([]string, 0, len(c.Members))
	for _, m := range c.Members {
		names = append(names, m.Display())
	}
	if len(names) == 0 {
		if c.Group {
			return "Group chat"
		}
		return "Notes to self"
	}
	return strings.Join(names, ", ")
}

func (c *Chat) Member(id int64) (User, bool) {
	i := slices.IndexFunc(c.Members, func(u User) bool { return u.ID == id })
	if i < 0 {
		return User{}, false
	}
	return c.Members[i], true
}

// Clone copies the chat deeply enough to hand it to another goroutine.
func (c *Chat) Clone() Chat {
	out := *c
	out.Members = slices.Clone(c.Members)
	out.Admins = slices.Clone(c.Admins)
	out.Reads = make(map[int64]time.Time, len(c.Reads))
	for k, v := range c.Reads {
		out.Reads[k] = v
	}
	return out
}

type Kind string

const (
	KindImage   Kind = "image"
	KindVideo   Kind = "video"
	KindGIF     Kind = "gif"
	KindSticker Kind = "sticker"
	KindVoice   Kind = "voice"
	KindFile    Kind = "file"
	KindShare   Kind = "share" // post, reel, story or profile
	KindLink    Kind = "link"
	KindNotice  Kind = "notice" // something this app can't show
)

type Attachment struct {
	Kind       Kind   `json:"kind"`
	URL        string `json:"url,omitempty"`
	PreviewURL string `json:"preview,omitempty"`
	Width      int    `json:"w,omitempty"`
	Height     int    `json:"h,omitempty"`
	DurationMS int    `json:"ms,omitempty"`
	Name       string `json:"name,omitempty"`
	Title      string `json:"title,omitempty"`
	Subtitle   string `json:"subtitle,omitempty"`
	Quote      string `json:"quote,omitempty"`
	Link       string `json:"link,omitempty"`      // web page
	TargetID   string `json:"target_id,omitempty"` // media ID of a shared post
}

// Preview is the URL of the picture to show inline, if there is one.
func (a Attachment) Preview() string {
	if a.PreviewURL != "" {
		return a.PreviewURL
	}
	if a.Kind == KindImage || a.Kind == KindSticker {
		return a.URL
	}
	return ""
}

type Reaction struct {
	UserID int64  `json:"user"`
	Emoji  string `json:"emoji"`
	LogID  string `json:"log_id,omitempty"`
}

type Status string

const (
	StatusSent    Status = ""
	StatusPending Status = "pending"
	StatusFailed  Status = "failed"
)

type Message struct {
	ID          string       `json:"id"`
	ChatID      string       `json:"chat"`
	OTID        string       `json:"otid,omitempty"` // client-generated ID
	SenderID    int64        `json:"sender"`
	SenderName  string       `json:"sender_name,omitempty"`
	Time        time.Time    `json:"time"`
	Text        string       `json:"text,omitempty"`
	Attachments []Attachment `json:"att,omitempty"`
	Reactions   []Reaction   `json:"reactions,omitempty"`
	ReplyID     string       `json:"reply,omitempty"`
	ReplyName   string       `json:"reply_name,omitempty"`
	ReplyText   string       `json:"reply_text,omitempty"`
	Edits       int          `json:"edits,omitempty"`
	Forwarded   bool         `json:"fwd,omitempty"`
	System      bool         `json:"system,omitempty"`
	Status      Status       `json:"status,omitempty"`
	Error       string       `json:"error,omitempty"`
}

// Summary is a one-line description for the chat list, quotes and notifications.
func (m *Message) Summary() string {
	if m.Text != "" {
		return strings.Join(strings.Fields(strings.ReplaceAll(m.Text, "\n> ", "\n")), " ")
	}
	if len(m.Attachments) == 0 {
		return ""
	}
	a := m.Attachments[0]
	switch a.Kind {
	case KindImage:
		return "Photo"
	case KindVideo:
		return "Video"
	case KindGIF:
		return "GIF"
	case KindSticker:
		return "Sticker"
	case KindVoice:
		return "Voice message"
	case KindFile:
		return "File: " + a.Name
	case KindShare, KindLink:
		if a.Title != "" {
			return "Shared: " + a.Title
		}
		return "Shared a link"
	default:
		return a.Title
	}
}

const (
	MaxTextLength = 1000
	MaxFileSize   = 25 * 1000 * 1000
	MaxEdits      = 5
	EditWindow    = 15 * time.Minute
)

type Sticker struct {
	ID, Name, URL string
}

type StickerPack struct {
	Name     string
	Stickers []Sticker
}
