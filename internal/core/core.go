// Package core holds the app's state. It applies events from the backend,
// keeps the local store up to date and runs the user's actions.
package core

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"igloo/internal/backend"
	"igloo/internal/model"
	"igloo/internal/store"
)

const (
	typingInterval = 4 * time.Second
	typingExpiry   = 7 * time.Second
)

type Options struct {
	Backend  backend.Backend
	Store    *store.Store
	Receipts bool
	Typing   bool
}

// Update tells the UI that something changed.
type Update struct {
	ChatID string
	// Incoming is set for a new message that may deserve a notification.
	Incoming *model.Message
	Notice   string
}

type Status struct {
	State  backend.State
	Detail string
	URL    string
}

type typer struct {
	name  string
	until time.Time
}

type Core struct {
	be backend.Backend
	st *store.Store

	updates chan Update

	mu        sync.Mutex
	self      model.User
	status    Status
	chats     map[string]*model.Chat
	msgs      map[string][]model.Message // loaded chats, oldest first
	busy      map[string]bool
	typers    map[string]map[string]typer
	moreChats bool
	receipts  bool
	typing    bool
	lastTyped map[string]time.Time
	media     map[string]backend.Media // failed or pending uploads, for retrying
	stored    error
}

func New(opts Options) (*Core, error) {
	c := &Core{
		be: opts.Backend, st: opts.Store, receipts: opts.Receipts, typing: opts.Typing,
		updates: make(chan Update, 64), chats: map[string]*model.Chat{}, msgs: map[string][]model.Message{},
		busy: map[string]bool{}, typers: map[string]map[string]typer{}, lastTyped: map[string]time.Time{},
		media: map[string]backend.Media{}, moreChats: true,
	}
	chats, err := opts.Store.Chats()
	if err != nil {
		return nil, err
	}
	for i := range chats {
		c.chats[chats[i].ID] = &chats[i]
	}
	return c, nil
}

func (c *Core) Updates() <-chan Update { return c.updates }

// changed asks the UI to redraw. A full queue means it's about to anyway.
func (c *Core) changed(chatID string) {
	select {
	case c.updates <- Update{ChatID: chatID}:
	default:
	}
}

// Run connects and applies events until ctx ends.
func (c *Core) Run(ctx context.Context) {
	go c.Connect(ctx)
	for {
		select {
		case ev := <-c.be.Events():
			u := c.apply(ev)
			if u == nil {
				continue
			}
			select {
			case c.updates <- *u:
			case <-ctx.Done():
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

func (c *Core) Connect(ctx context.Context) {
	if err := c.be.Connect(ctx); err != nil && ctx.Err() == nil {
		c.mu.Lock()
		if c.status.State != backend.StateStopped {
			c.status = Status{State: backend.StateStopped, Detail: err.Error()}
		}
		c.mu.Unlock()
		select {
		case c.updates <- Update{}:
		case <-ctx.Done():
		}
	}
}

// --- State for the UI. Everything returned is a copy.

func (c *Core) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

func (c *Core) Self() model.User {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.self
}

func (c *Core) RequestStats() (int, int) { return c.be.RequestStats() }

// Chats lists the inbox or the message requests: pinned first, then newest.
func (c *Core) Chats(requests bool) []model.Chat {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []model.Chat
	for _, chat := range c.chats {
		if chat.IsRequest() == requests {
			out = append(out, chat.Clone())
		}
	}
	slices.SortFunc(out, func(a, b model.Chat) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		return cmp.Or(b.Activity.Compare(a.Activity), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func (c *Core) Chat(id string) (model.Chat, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	chat, ok := c.chats[id]
	if !ok {
		return model.Chat{}, false
	}
	return chat.Clone(), true
}

func (c *Core) Messages(id string) []model.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.msgs[id])
}

func (c *Core) MoreChats() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.moreChats
}

func (c *Core) Busy(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.busy[id]
}

// Typing lists who is typing in a chat right now.
func (c *Core) Typing(id string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var names []string
	for _, t := range c.typers[id] {
		if time.Now().Before(t.until) {
			names = append(names, t.name)
		}
	}
	slices.Sort(names)
	return names
}

func (c *Core) Search(text string) ([]model.Message, error) { return c.st.Search(text, 200) }

func (c *Core) Receipts() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.receipts
}

func (c *Core) SetReceipts(on bool) {
	c.mu.Lock()
	c.receipts = on
	c.mu.Unlock()
}

func (c *Core) TypingEnabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.typing
}

func (c *Core) SetTypingEnabled(on bool) {
	c.mu.Lock()
	c.typing = on
	c.mu.Unlock()
	c.be.EnableTyping(on)
}

// --- Applying events. Callers hold c.mu for the lower-case helpers.

func (c *Core) keep(err error) {
	if err != nil {
		c.stored = err
	}
}

func (c *Core) putChat(chat *model.Chat) {
	if !chat.Draft {
		c.keep(c.st.PutChat(*chat))
	}
}

func (c *Core) load(id string) error {
	if _, ok := c.msgs[id]; ok {
		return nil
	}
	msgs, err := c.st.Messages(id)
	if err != nil {
		return err
	}
	for i := range msgs {
		if msgs[i].Status == model.StatusPending { // the app closed while sending
			msgs[i].Status, msgs[i].Error = model.StatusFailed, "interrupted"
		}
	}
	if msgs == nil {
		msgs = []model.Message{}
	}
	c.msgs[id] = msgs
	return nil
}

func compareMessages(a, b model.Message) int {
	return cmp.Or(a.Time.Compare(b.Time), cmp.Compare(a.ID, b.ID))
}

// put adds or replaces a message. It reports whether the message is new.
func (c *Core) put(m model.Message) bool {
	c.keep(c.load(m.ChatID))
	msgs := c.msgs[m.ChatID]
	i := slices.IndexFunc(msgs, func(o model.Message) bool {
		return o.ID == m.ID || (m.OTID != "" && o.OTID == m.OTID)
	})
	if i >= 0 {
		if msgs[i].ID != m.ID {
			c.keep(c.st.DeleteMessage(m.ChatID, msgs[i].ID))
		}
		msgs = slices.Delete(msgs, i, i+1)
	}
	at, _ := slices.BinarySearchFunc(msgs, m, compareMessages)
	c.msgs[m.ChatID] = slices.Insert(msgs, at, m)
	c.keep(c.st.PutMessages(m))
	return i < 0
}

func (c *Core) update(chatID, id string, fn func(*model.Message)) bool {
	c.keep(c.load(chatID))
	for i := range c.msgs[chatID] {
		if m := &c.msgs[chatID][i]; m.ID == id {
			fn(m)
			c.keep(c.st.PutMessages(*m))
			return true
		}
	}
	return false
}

func (c *Core) remove(chatID, id string) {
	c.keep(c.load(chatID))
	c.msgs[chatID] = slices.DeleteFunc(c.msgs[chatID], func(m model.Message) bool { return m.ID == id })
	c.keep(c.st.DeleteMessage(chatID, id))
	c.refreshSnippet(chatID)
}

func (c *Core) refreshSnippet(chatID string) {
	if chat, msgs := c.chats[chatID], c.msgs[chatID]; chat != nil && len(msgs) > 0 {
		chat.Snippet = c.snippet(chat, &msgs[len(msgs)-1])
		c.putChat(chat)
	}
}

func (c *Core) snippet(chat *model.Chat, m *model.Message) string {
	s := m.Summary()
	switch {
	case m.System || s == "":
		return s
	case m.SenderID == c.self.ID:
		return "You: " + s
	case chat.Group && m.SenderName != "":
		return m.SenderName + ": " + s
	}
	return s
}

// setReaction keeps at most one reaction per user, as Instagram does.
func setReaction(m *model.Message, r model.Reaction) {
	m.Reactions = slices.DeleteFunc(slices.Clone(m.Reactions), func(o model.Reaction) bool {
		return (r.UserID != 0 && o.UserID == r.UserID) || (r.LogID != "" && o.LogID == r.LogID)
	})
	if r.Emoji != "" {
		m.Reactions = append(m.Reactions, r)
	}
}

func (c *Core) apply(ev backend.Event) *Update {
	c.mu.Lock()
	defer c.mu.Unlock()
	u := &Update{}
	switch ev := ev.(type) {
	case backend.StateChanged:
		// A stop explains itself, and later events from closing connections must not hide that.
		if c.status.State != backend.StateStopped || ev.State == backend.StateConnecting {
			c.status = Status{ev.State, ev.Detail, ev.URL}
		}
	case backend.Self:
		if c.self = ev.User; c.self.Name == "" {
			c.self.Name = "You"
		}
	case backend.ChatList:
		// Messages may have been missed, so every chat needs a look when it's next opened.
		for _, chat := range c.chats {
			if chat.Synced {
				chat.Synced = false
				c.putChat(chat)
			}
		}
		for _, chat := range ev.Chats {
			c.mergeChat(chat)
		}
		c.moreChats = ev.More
	case backend.ChatUpdated:
		c.mergeChat(ev.Chat)
		if chat := c.chats[ev.Chat.ID]; ev.Chat.Synced {
			chat.Synced, chat.Cursor, chat.More = true, ev.Chat.Cursor, ev.Chat.More
			c.putChat(chat)
		}
		u.ChatID = ev.Chat.ID
	case backend.ChatPatched:
		c.patch(ev.Patch)
		u.ChatID = ev.Patch.ChatID
	case backend.ChatRemoved:
		c.forget(ev.ChatID)
	case backend.MessageAdded:
		u.ChatID = ev.Message.ChatID
		u.Incoming = c.added(ev)
	case backend.MessageEdited:
		u.ChatID = ev.ChatID
		c.update(ev.ChatID, ev.MessageID, func(m *model.Message) {
			if m.Text != ev.Text {
				m.Text = ev.Text
				m.Edits++
			}
		})
		c.refreshSnippet(ev.ChatID)
	case backend.MessageRemoved:
		u.ChatID = ev.ChatID
		c.remove(ev.ChatID, ev.MessageID)
	case backend.ReactionSet:
		u.ChatID = ev.ChatID
		c.update(ev.ChatID, ev.MessageID, func(m *model.Message) { setReaction(m, ev.Reaction) })
	case backend.ReadUpTo:
		u.ChatID = ev.ChatID
		c.read(ev)
	case backend.Typing:
		for _, chat := range c.chats {
			if chat.LongID == ev.LongChatID && ev.LongChatID != "" {
				u.ChatID = chat.ID
				c.setTyper(chat, ev)
			}
		}
	case backend.Notice:
		u.Notice = ev.Text
	case backend.Checkpoint:
		if c.stored == nil {
			ev.Commit()
			return nil
		}
	}
	if c.stored != nil && u.Notice == "" {
		u.Notice = "Couldn't save to the local history: " + c.stored.Error()
		c.stored = nil
	}
	return u
}

func (c *Core) setTyper(chat *model.Chat, ev backend.Typing) {
	if !ev.On {
		delete(c.typers[chat.ID], ev.UserIGID)
		return
	}
	for _, u := range chat.Members {
		if u.IGID == ev.UserIGID {
			if c.typers[chat.ID] == nil {
				c.typers[chat.ID] = map[string]typer{}
			}
			c.typers[chat.ID][ev.UserIGID] = typer{u.Display(), time.Now().Add(typingExpiry)}
		}
	}
}

// mergeChat takes fresh server data but keeps what only the app knows.
func (c *Core) mergeChat(chat model.Chat) {
	if old := c.chats[chat.ID]; old != nil {
		chat.Synced, chat.Cursor, chat.More = old.Synced, old.Cursor, old.More
		if chat.Snippet == "" {
			chat.Snippet = old.Snippet
		}
		if chat.Folder == "" {
			chat.Folder = old.Folder
		}
		if chat.LongID == "" {
			chat.LongID = old.LongID
		}
		if chat.Activity.Before(old.Activity) {
			chat.Activity, chat.Snippet = old.Activity, old.Snippet
		}
		reads := old.Clone().Reads
		for id, t := range chat.Reads {
			if t.After(reads[id]) {
				reads[id] = t
			}
		}
		chat.Reads = reads
	} else {
		chat = chat.Clone()
		chat.Synced = false
	}
	c.chats[chat.ID] = &chat
	c.putChat(&chat)
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

func (c *Core) patch(p backend.Patch) {
	chat := c.chats[p.ChatID]
	if chat == nil {
		return
	}
	set(&chat.Title, p.Title)
	set(&chat.AvatarURL, p.AvatarURL)
	set(&chat.Folder, p.Folder)
	set(&chat.Muted, p.Muted)
	set(&chat.Pinned, p.Pinned)
	set(&chat.Unread, p.Unread)
	members := slices.Clone(chat.Members)
	for _, u := range p.AddMembers {
		if u.ID != c.self.ID && !slices.ContainsFunc(members, func(o model.User) bool { return o.ID == u.ID }) {
			members = append(members, u)
		}
	}
	chat.Members = slices.DeleteFunc(members, func(u model.User) bool { return p.RemoveMember != 0 && u.ID == p.RemoveMember })
	c.putChat(chat)
}

func (c *Core) forget(id string) {
	delete(c.chats, id)
	delete(c.msgs, id)
	delete(c.typers, id)
	c.keep(c.st.DeleteChat(id))
}

func (c *Core) added(ev backend.MessageAdded) *model.Message {
	m := ev.Message
	chat := c.chats[m.ChatID]
	if chat == nil {
		chat = &model.Chat{ID: m.ChatID, Activity: m.Time}
		if ev.SenderUser != nil && ev.SenderUser.ID != c.self.ID {
			chat.Members = []model.User{*ev.SenderUser}
		}
		c.chats[m.ChatID] = chat
	}
	if m.SenderName == "" {
		if u, ok := chat.Member(m.SenderID); ok {
			m.SenderName = u.Display()
		}
	}
	isNew := c.put(m)
	fromSelf := m.SenderID == c.self.ID
	if !m.Time.Before(chat.Activity) {
		chat.Activity = m.Time
		chat.Snippet = c.snippet(chat, &m)
	}
	if fromSelf {
		chat.Unread = false
	} else {
		for igid, t := range c.typers[chat.ID] {
			if t.name == m.SenderName {
				delete(c.typers[chat.ID], igid)
			}
		}
	}
	incoming := isNew && !fromSelf && !m.System && m.Time.After(chat.Reads[c.self.ID])
	if incoming {
		chat.Unread = true
	}
	c.putChat(chat)
	if !incoming || chat.Muted {
		return nil
	}
	return &m
}

func (c *Core) read(ev backend.ReadUpTo) {
	chat := c.chats[ev.ChatID]
	if chat == nil {
		return
	}
	next := chat.Clone()
	if ev.Time.After(next.Reads[ev.UserID]) {
		next.Reads[ev.UserID] = ev.Time
	}
	if ev.UserID == c.self.ID && !ev.Time.Before(chat.Activity) {
		next.Unread = false
	}
	c.chats[ev.ChatID] = &next
	c.putChat(&next)
}

// --- Loading history

var ErrBusy = errors.New("already loading")

func (c *Core) begin(id string) bool {
	if c.busy[id] {
		return false
	}
	c.busy[id] = true
	return true
}

func (c *Core) end(id string) {
	c.mu.Lock()
	delete(c.busy, id)
	c.mu.Unlock()
}

// Preload makes stored messages available without any request.
func (c *Core) Preload(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.load(id)
}

// Open makes sure the newest messages of a chat are loaded. It only asks the
// server when events may have been missed.
func (c *Core) Open(ctx context.Context, id string) error {
	c.mu.Lock()
	chat := c.chats[id]
	if chat == nil {
		c.mu.Unlock()
		return errors.New("this chat is gone")
	}
	if err := c.load(id); err != nil {
		c.mu.Unlock()
		return err
	}
	if chat.Synced || chat.Draft || !c.begin(id) {
		c.mu.Unlock()
		return nil
	}
	snapshot := chat.Clone()
	c.mu.Unlock()
	c.changed(id)
	defer c.end(id)

	fresh, page, err := c.be.OpenChat(ctx, snapshot)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.chats[id] == nil {
		return nil
	}
	c.mergeChat(fresh)
	chat = c.chats[id]
	if c.reconcile(id, page.Messages) || chat.Cursor == "" {
		chat.Cursor, chat.More = page.Cursor, page.More
	}
	chat.Synced = true
	c.putChat(chat)
	return nil
}

// reconcile merges the newest page into the stored history. If the two don't
// overlap there's a gap, so the old history is dropped; it reports whether it was.
func (c *Core) reconcile(id string, page []model.Message) (dropped bool) {
	if len(page) == 0 {
		return false
	}
	inPage := map[string]bool{}
	for _, m := range page {
		inPage[m.ID] = true
	}
	overlap := slices.ContainsFunc(c.msgs[id], func(m model.Message) bool { return inPage[m.ID] })
	oldest := page[0].Time
	newest := page[len(page)-1].Time
	kept := c.msgs[id][:0:0]
	for _, m := range c.msgs[id] {
		// Within the page's time range, anything the server doesn't list was unsent.
		if m.Status != model.StatusSent || m.Time.After(newest) || (overlap && m.Time.Before(oldest)) {
			kept = append(kept, m)
		}
	}
	c.msgs[id] = kept
	c.keep(c.st.ClearMessages(id))
	c.keep(c.st.PutMessages(kept...))
	for _, m := range page {
		c.put(m)
	}
	return !overlap
}

// Older loads the page before the oldest loaded message.
func (c *Core) Older(ctx context.Context, id string) error {
	c.mu.Lock()
	chat := c.chats[id]
	if chat == nil || !chat.Synced || !chat.More || chat.Cursor == "" || !c.begin(id) {
		c.mu.Unlock()
		return nil
	}
	snapshot := chat.Clone()
	c.mu.Unlock()
	c.changed(id)
	defer c.end(id)
	page, err := c.be.History(ctx, snapshot)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if chat = c.chats[id]; chat == nil {
		return nil
	}
	for _, m := range page.Messages {
		c.put(m)
	}
	chat.Cursor, chat.More = page.Cursor, page.More && len(page.Messages) > 0
	c.putChat(chat)
	return nil
}

const chatListBusy = "\x00chats"

// LoadMoreChats fetches the next page of the inbox.
func (c *Core) LoadMoreChats(ctx context.Context) error {
	c.mu.Lock()
	if !c.moreChats || c.status.State != backend.StateConnected || !c.begin(chatListBusy) {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	defer c.end(chatListBusy)
	chats, more, err := c.be.MoreChats(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, chat := range chats {
		c.mergeChat(chat)
	}
	c.moreChats = more
	return nil
}
