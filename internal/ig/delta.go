package ig

import (
	"context"

	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"

	"igloo/internal/backend"
	"igloo/internal/model"
)

func ptr[T any](v T) *T { return &v }

func (b *Backend) patch(p backend.Patch) { b.emit(backend.ChatPatched{Patch: p}) }

func (b *Backend) handleDelta(d *slidetypes.Delta) {
	chat := d.ThreadIGID
	if ev, ok := d.Data.(*slidetypes.NewMessageEvent); ok && chat == "" && ev.Message != nil {
		chat = ev.Message.ThreadFBID // some message types only have the ID here
	}
	if chat == "" {
		return
	}
	switch ev := d.Data.(type) {
	case *slidetypes.NewMessageEvent:
		b.newMessage(chat, ev.Message)
	case *slidetypes.AdminMessageEvent:
		b.newMessage(chat, ev.Message)
	case *slidetypes.EditMessageEvent:
		b.emit(backend.MessageEdited{ChatID: chat, MessageID: ev.MessageID, Text: ev.TextBody})
	case *slidetypes.DeleteMessageEvent:
		b.emit(backend.MessageRemoved{ChatID: chat, MessageID: ev.MessageID})
	case *slidetypes.CreateReactionEvent:
		b.emit(backend.ReactionSet{ChatID: chat, MessageID: ev.MessageID, Reaction: convertReaction(&ev.Reaction)})
	case *slidetypes.DeleteReactionEvent:
		r := convertReaction(&ev.Reaction)
		r.Emoji = ""
		b.emit(backend.ReactionSet{ChatID: chat, MessageID: ev.MessageID, Reaction: r})
	case *slidetypes.MarkReadEvent:
		b.mu.Lock()
		self := b.self.ID
		b.mu.Unlock()
		b.emit(backend.ReadUpTo{ChatID: chat, UserID: self, Time: ev.ReadTimestampMS.Time})
	case *slidetypes.ReadReceiptEvent:
		b.emit(backend.ReadUpTo{ChatID: chat, UserID: ev.ReadReceipt.ParticipantFBID, Time: ev.ReadReceipt.WatermarkTimestampMS.Time})
	case *slidetypes.MarkUnreadEvent:
		b.patch(backend.Patch{ChatID: chat, Unread: &ev.MarkedAsUnread})
	case *slidetypes.DeleteThreadEvent:
		b.mu.Lock()
		delete(b.known, chat)
		b.mu.Unlock()
		b.emit(backend.ChatRemoved{ChatID: chat})
	case *slidetypes.PinThreadEvent:
		b.patch(backend.Patch{ChatID: chat, Pinned: &ev.IsPinned})
	case *slidetypes.MuteThreadEvent:
		b.patch(backend.Patch{ChatID: chat, Muted: &ev.IsMutedNow})
	case *slidetypes.UpdateThreadFolderEvent:
		b.patch(backend.Patch{ChatID: chat, Folder: &ev.Folder})
	case *slidetypes.UpdateThreadNameEvent:
		b.patch(backend.Patch{ChatID: chat, Title: &ev.ThreadName})
		b.newMessage(chat, ev.Message)
	case *slidetypes.UpdateThreadImageEvent:
		b.patch(backend.Patch{ChatID: chat, AvatarURL: &ev.ThreadImage.URI})
		b.newMessage(chat, ev.Message)
	case *slidetypes.ParticipantJoinEvent:
		p := backend.Patch{ChatID: chat}
		if t := ev.Thread.AsIGDirectThread; t != nil {
			for _, u := range t.Users {
				if u != nil {
					p.AddMembers = append(p.AddMembers, convertUser(u))
				}
			}
		}
		b.patch(p)
		b.newMessage(chat, ev.Message)
	case *slidetypes.ParticipantLeaveEvent:
		b.patch(backend.Patch{ChatID: chat, RemoveMember: ev.LeftParticipantFBID})
		b.newMessage(chat, ev.Message)
	}
}

func (b *Backend) newMessage(chatID string, m *slidetypes.Message) {
	if m == nil {
		return
	}
	ev := backend.MessageAdded{Message: convertMessage(m, chatID)}
	if m.Sender != nil && m.Sender.UserDict.InteropMessagingUserFBID != 0 {
		ev.SenderUser = ptr(convertUser(&m.Sender.UserDict))
	}
	if b.markKnown(chatID) {
		// A chat we've never seen: one request gets its details.
		go b.fetchNew(chatID, ev)
		return
	}
	b.emit(ev)
}

func (b *Backend) fetchNew(chatID string, first backend.MessageAdded) {
	b.mu.Lock()
	ctx := b.ctx
	b.mu.Unlock()
	chat, page, err := b.OpenChat(ctx, model.Chat{ID: chatID})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		chat = model.Chat{ID: chatID, Activity: first.Message.Time}
		if first.SenderUser != nil {
			chat.Members = []model.User{*first.SenderUser}
		}
		b.emit(backend.Notice{Text: "Couldn't load a new chat's details: " + err.Error()})
	} else {
		chat.Synced, chat.Cursor, chat.More = true, page.Cursor, page.More
	}
	b.emit(backend.ChatUpdated{Chat: chat})
	for _, m := range page.Messages {
		if m.ID != first.Message.ID {
			b.emit(backend.MessageAdded{Message: m})
		}
	}
	b.emit(first)
}

func withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, requestTimeout)
}
