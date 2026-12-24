package core

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"igloo/internal/backend"
	"igloo/internal/model"
)

func (c *Core) chat(id string) (model.Chat, error) {
	chat, ok := c.Chat(id)
	if !ok {
		return chat, errors.New("this chat is gone")
	}
	return chat, nil
}

// pending shows a message straight away, before the server has it.
func (c *Core) pending(chatID, replyTo string, m model.Message) model.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m.OTID == "" {
		m.OTID = backend.NewOTID()
	}
	m.ID = "local:" + m.OTID
	m.ChatID, m.SenderID, m.SenderName = chatID, c.self.ID, c.self.Display()
	m.Time, m.Status, m.Error = time.Now(), model.StatusPending, ""
	if msgs := c.msgs[chatID]; len(msgs) > 0 && !m.Time.After(msgs[len(msgs)-1].Time) {
		m.Time = msgs[len(msgs)-1].Time.Add(time.Millisecond) // our clock is behind
	}
	if replyTo != "" {
		m.ReplyID = replyTo
		for _, o := range c.msgs[chatID] {
			if o.ID == replyTo {
				m.ReplyName, m.ReplyText = o.SenderName, o.Summary()
			}
		}
	}
	c.put(m)
	if chat := c.chats[chatID]; chat != nil {
		chat.Activity, chat.Snippet = m.Time, c.snippet(chat, &m)
		c.putChat(chat)
	}
	c.changed(chatID)
	return m
}

func (c *Core) finish(m model.Message, s backend.Sent, err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.update(m.ChatID, m.ID, func(m *model.Message) { m.Status, m.Error = model.StatusFailed, err.Error() })
		return err
	}
	delete(c.media, m.OTID)
	if s.ChatID != "" && s.ChatID != m.ChatID {
		c.adopt(m.ChatID, s.ChatID)
		m.ChatID = s.ChatID
	}
	// The live event may have arrived first, with more details than we have.
	for _, o := range c.msgs[m.ChatID] {
		if o.ID == s.ID {
			return nil
		}
	}
	m.ID, m.Status = s.ID, model.StatusSent
	if !s.Time.IsZero() {
		m.Time = s.Time
	}
	c.put(m)
	return nil
}

// adopt replaces a draft chat with the real one the server made.
func (c *Core) adopt(draft, id string) {
	old := c.chats[draft]
	if old == nil {
		return
	}
	if c.chats[id] == nil {
		chat := old.Clone()
		chat.ID, chat.Draft = id, false
		chat.Synced = false // its other IDs are still unknown
		c.chats[id] = &chat
		c.putChat(&chat)
	}
	c.forget(draft)
}

func (c *Core) SendText(ctx context.Context, chatID, text, replyTo string) (string, error) {
	if n := utf8.RuneCountInString(text); n > model.MaxTextLength {
		return chatID, fmt.Errorf("that's %d characters; Instagram allows %d", n, model.MaxTextLength)
	}
	chat, err := c.chat(chatID)
	if err != nil {
		return chatID, err
	}
	return c.sendText(ctx, chat, c.pending(chatID, replyTo, model.Message{Text: text}))
}

// sendText returns the chat's ID, which changes when the first message creates the chat.
func (c *Core) sendText(ctx context.Context, chat model.Chat, m model.Message) (string, error) {
	c.mu.Lock()
	delete(c.lastTyped, chat.ID)
	c.mu.Unlock()
	s, err := c.be.SendText(ctx, chat, backend.Outgoing{OTID: m.OTID, Text: m.Text, ReplyTo: m.ReplyID})
	if err = c.finish(m, s, err); err == nil && s.ChatID != "" {
		return s.ChatID, nil
	}
	return chat.ID, err
}

func (c *Core) SendMedia(ctx context.Context, chatID, replyTo string, m backend.Media, att model.Attachment) error {
	chat, err := c.chat(chatID)
	if err != nil {
		return err
	}
	if chat.Draft {
		return errors.New("send a text message first to start this chat")
	}
	if len(m.Data) > model.MaxFileSize {
		return errors.New("that's over Instagram's 25 MB limit")
	}
	msg := c.pending(chatID, replyTo, model.Message{Attachments: []model.Attachment{att}})
	m.OTID, m.ReplyTo = msg.OTID, replyTo
	c.mu.Lock()
	c.media[msg.OTID] = m
	c.mu.Unlock()
	s, err := c.be.SendMedia(ctx, chat, m)
	return c.finish(msg, s, err)
}

func (c *Core) Stickers(ctx context.Context) ([]model.StickerPack, error) { return c.be.Stickers(ctx) }

func (c *Core) SendSticker(ctx context.Context, chatID, replyTo string, st model.Sticker) error {
	chat, err := c.chat(chatID)
	if err != nil {
		return err
	}
	if chat.Draft {
		return errors.New("send a text message first to start this chat")
	}
	msg := c.pending(chatID, replyTo, model.Message{Attachments: []model.Attachment{
		{Kind: model.KindSticker, URL: st.URL, Name: st.Name, TargetID: st.ID}}})
	s, err := c.be.SendSticker(ctx, chat, st.ID, replyTo, msg.OTID)
	return c.finish(msg, s, err)
}

// Retry sends a failed message again with the same client ID, so that
// Instagram drops the duplicate if the first attempt did arrive.
func (c *Core) Retry(ctx context.Context, m model.Message) error {
	chat, err := c.chat(m.ChatID)
	if err != nil {
		return err
	}
	c.mu.Lock()
	media, hasMedia := c.media[m.OTID]
	c.mu.Unlock()
	if len(m.Attachments) > 0 && !hasMedia && m.Attachments[0].Kind != model.KindSticker {
		return errors.New("the file is no longer loaded; attach it again")
	}
	msg := c.pending(m.ChatID, m.ReplyID, m)
	var s backend.Sent
	switch {
	case hasMedia:
		s, err = c.be.SendMedia(ctx, chat, media)
	case len(m.Attachments) > 0:
		s, err = c.be.SendSticker(ctx, chat, m.Attachments[0].TargetID, m.ReplyID, m.OTID)
	default:
		_, err = c.sendText(ctx, chat, msg)
		return err
	}
	return c.finish(msg, s, err)
}

// Discard drops a message that failed to send.
func (c *Core) Discard(m model.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.media, m.OTID)
	c.remove(m.ChatID, m.ID)
}

// CanEdit explains why a message can't be edited, or returns nil.
func (c *Core) CanEdit(m model.Message) error {
	switch {
	case m.SenderID != c.Self().ID || m.System:
		return errors.New("you can only edit your own messages")
	case m.Text == "" || m.Status != model.StatusSent:
		return errors.New("only sent text messages can be edited")
	case time.Since(m.Time) > model.EditWindow:
		return errors.New("Instagram only allows edits for 15 minutes")
	case m.Edits >= model.MaxEdits:
		return errors.New("Instagram allows at most 5 edits")
	}
	return nil
}

func (c *Core) Edit(ctx context.Context, m model.Message, text string) error {
	if err := c.CanEdit(m); err != nil {
		return err
	}
	if n := utf8.RuneCountInString(text); n > model.MaxTextLength {
		return fmt.Errorf("that's %d characters; Instagram allows %d", n, model.MaxTextLength)
	}
	chat, err := c.chat(m.ChatID)
	if err != nil {
		return err
	}
	if err = c.be.Edit(ctx, chat, m.ID, text); err != nil {
		return err
	}
	c.apply(backend.MessageEdited{ChatID: m.ChatID, MessageID: m.ID, Text: text})
	return nil
}

func (c *Core) Unsend(ctx context.Context, m model.Message) error {
	chat, err := c.chat(m.ChatID)
	if err != nil {
		return err
	}
	if err = c.be.Unsend(ctx, chat, m.ID); err == nil {
		c.apply(backend.MessageRemoved{ChatID: m.ChatID, MessageID: m.ID})
	}
	return err
}

// React sets the user's reaction, or removes it when it's the same one again.
func (c *Core) React(ctx context.Context, m model.Message, emoji string) error {
	chat, err := c.chat(m.ChatID)
	if err != nil {
		return err
	}
	self := c.Self().ID
	previous := model.Reaction{UserID: self}
	for _, r := range m.Reactions {
		if r.UserID == self {
			previous = r
		}
	}
	remove := previous.Emoji == emoji
	next := model.Reaction{UserID: self}
	if !remove {
		next.Emoji = emoji
	}
	c.apply(backend.ReactionSet{ChatID: m.ChatID, MessageID: m.ID, Reaction: next})
	c.changed(m.ChatID)
	if err = c.be.React(ctx, chat, m.ID, emoji, remove); err != nil {
		c.apply(backend.ReactionSet{ChatID: m.ChatID, MessageID: m.ID, Reaction: previous})
	}
	return err
}

// ErrReceiptSkipped means a chat was only marked read in this app.
var ErrReceiptSkipped = errors.New("read receipt not sent: close to the hourly request limit")

// nearCap reports whether the requests left are better spent on messages.
func (c *Core) nearCap() bool {
	used, limit := c.be.RequestStats()
	return used*5 > limit*4
}

// ReceiptsPaused reports whether read receipts are on but currently skipped.
func (c *Core) ReceiptsPaused() bool { return c.Receipts() && c.nearCap() }

// MarkRead clears the unread mark, and tells the server if read receipts are on.
func (c *Core) MarkRead(ctx context.Context, chatID string) error {
	c.mu.Lock()
	chat := c.chats[chatID]
	if chat == nil || !chat.Unread || chat.Draft {
		c.mu.Unlock()
		return nil
	}
	chat.Unread = false
	c.putChat(chat)
	var last *model.Message
	for i := len(c.msgs[chatID]) - 1; i >= 0 && last == nil; i-- {
		if m := c.msgs[chatID][i]; m.Status == model.StatusSent && m.SenderID != c.self.ID {
			last = &m
		}
	}
	// Accepting a request is what shows the sender you've seen it.
	quiet := !c.receipts || chat.IsRequest() || last == nil
	snapshot := chat.Clone()
	c.mu.Unlock()
	if quiet {
		return nil
	}
	if c.nearCap() {
		return ErrReceiptSkipped
	}
	return c.be.MarkRead(ctx, snapshot, last.ID, last.Time)
}

// Type reports typing at most every few seconds.
func (c *Core) Type(ctx context.Context, chatID string, typing bool) error {
	c.mu.Lock()
	chat := c.chats[chatID]
	last, active := c.lastTyped[chatID]
	if chat == nil || chat.Draft || chat.IsRequest() || !c.typing || c.status.State != backend.StateConnected ||
		(typing && time.Since(last) < typingInterval) || (!typing && !active) {
		c.mu.Unlock()
		return nil
	}
	if typing {
		c.lastTyped[chatID] = time.Now()
	} else {
		delete(c.lastTyped, chatID)
	}
	snapshot := chat.Clone()
	c.mu.Unlock()
	return c.be.SetTyping(ctx, snapshot, typing)
}

// act runs a chat action and applies its result locally once it worked.
func (c *Core) act(chatID string, do func(model.Chat) error, patch *backend.Patch) error {
	chat, err := c.chat(chatID)
	if err != nil {
		return err
	}
	if chat.Draft {
		return errors.New("this chat doesn't exist yet; send a message first")
	}
	if err = do(chat); err == nil && patch != nil {
		patch.ChatID = chatID
		c.apply(backend.ChatPatched{Patch: *patch})
	}
	return err
}

func (c *Core) Mute(ctx context.Context, id string, on bool) error {
	return c.act(id, func(chat model.Chat) error { return c.be.Mute(ctx, chat, on) }, &backend.Patch{Muted: &on})
}

func (c *Core) Pin(ctx context.Context, id string, on bool) error {
	return c.act(id, func(chat model.Chat) error { return c.be.Pin(ctx, chat, on) }, &backend.Patch{Pinned: &on})
}

func (c *Core) Accept(ctx context.Context, id string) error {
	folder := model.FolderInbox
	return c.act(id, func(chat model.Chat) error { return c.be.AcceptRequest(ctx, chat) }, &backend.Patch{Folder: &folder})
}

func (c *Core) Rename(ctx context.Context, id, title string) error {
	return c.act(id, func(chat model.Chat) error { return c.be.Rename(ctx, chat, title) }, &backend.Patch{Title: &title})
}

func (c *Core) SetPhoto(ctx context.Context, id string, data []byte) error {
	var patch *backend.Patch
	if data == nil {
		none := ""
		patch = &backend.Patch{AvatarURL: &none}
	}
	return c.act(id, func(chat model.Chat) error { return c.be.SetPhoto(ctx, chat, data) }, patch)
}

func (c *Core) AddMember(ctx context.Context, id string, u model.User) error {
	return c.act(id, func(chat model.Chat) error { return c.be.AddMember(ctx, chat, u) }, &backend.Patch{AddMembers: []model.User{u}})
}

func (c *Core) RemoveMember(ctx context.Context, id string, u model.User) error {
	return c.act(id, func(chat model.Chat) error { return c.be.RemoveMember(ctx, chat, u) }, &backend.Patch{RemoveMember: u.ID})
}

func (c *Core) Delete(ctx context.Context, id string) error {
	return c.gone(id, func(chat model.Chat) error {
		if chat.Draft {
			return nil
		}
		return c.be.DeleteChat(ctx, chat)
	})
}

func (c *Core) Leave(ctx context.Context, id string) error {
	return c.gone(id, func(chat model.Chat) error { return c.be.LeaveGroup(ctx, chat) })
}

func (c *Core) gone(id string, do func(model.Chat) error) error {
	chat, err := c.chat(id)
	if err != nil {
		return err
	}
	if err = do(chat); err == nil {
		c.apply(backend.ChatRemoved{ChatID: id})
	}
	return err
}

func (c *Core) Block(ctx context.Context, u model.User, on bool) error { return c.be.Block(ctx, u, on) }

func (c *Core) SearchPeople(ctx context.Context, query string) ([]model.User, error) {
	return c.be.Search(ctx, query)
}

// StartChat opens a chat with one person, or creates a group for more.
func (c *Core) StartChat(ctx context.Context, users []model.User) (string, error) {
	if len(users) == 0 {
		return "", errors.New("choose at least one person")
	}
	var chat model.Chat
	var err error
	if len(users) == 1 {
		c.mu.Lock()
		for _, o := range c.chats {
			if !o.Group && o.Key == users[0].ID {
				c.mu.Unlock()
				return o.ID, nil
			}
		}
		c.mu.Unlock()
		chat, err = c.be.StartDM(ctx, users[0])
	} else {
		chat, err = c.be.CreateGroup(ctx, users)
	}
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if chat.Draft {
		c.chats[chat.ID] = &chat
	} else {
		c.mergeChat(chat)
	}
	return chat.ID, nil
}

func (c *Core) ResolveShare(ctx context.Context, a model.Attachment) (string, model.Kind, error) {
	return c.be.ResolveShare(ctx, a)
}

func (c *Core) FetchMedia(ctx context.Context, url string) ([]byte, error) {
	return c.be.FetchMedia(ctx, url)
}
