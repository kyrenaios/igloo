// Package demo is a pretend Instagram account for trying and testing the app offline.
package demo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"igloo/internal/backend"
	"igloo/internal/model"
)

const SelfID = 1

type Backend struct {
	// Delay is how long each request pretends to take.
	Delay time.Duration
	// Quiet stops the pretend people from answering.
	Quiet bool

	mu     sync.Mutex
	ctx    context.Context
	events chan backend.Event
	chats  map[string]*model.Chat
	msgs   map[string][]model.Message
	people []model.User
	extra  []model.Chat
	fail   error
	calls  []string
	nextID int
	used   int
}

var _ backend.Backend = (*Backend)(nil)

func person(id int64, username, name string) model.User {
	return model.User{ID: id, IGID: strconv.FormatInt(id+9000, 10), Username: username, Name: name,
		AvatarURL: fmt.Sprintf("demo:///avatar-%d?seed=%d&w=160&h=160", id, id)}
}

func picture(seed, w, h int) model.Attachment {
	u := fmt.Sprintf("demo:///picture-%d?seed=%d&w=%d&h=%d", seed, seed, w, h)
	return model.Attachment{Kind: model.KindImage, URL: u, PreviewURL: u, Width: w, Height: h}
}

func New() *Backend {
	b := &Backend{events: make(chan backend.Event, 256), chats: map[string]*model.Chat{}, msgs: map[string][]model.Message{},
		Delay: 350 * time.Millisecond, nextID: 1000}
	b.people = []model.User{
		person(2, "maya.lind", "Maya Lind"), person(3, "tomasz.w", "Tomasz Wrona"), person(4, "jun_park", "Jun Park"),
		person(5, "noor.films", "Noor Haddad"), person(6, "eli.codes", "Eli Brandt"), person(7, "ayaka", "綾香 🌸"),
		person(8, "ridgeline.coffee", "Ridgeline Coffee"), person(9, "sam.o", "Sam Okafor"),
	}
	b.seed()
	return b
}

func (b *Backend) seed() {
	now := time.Now()
	p := b.people
	add := func(id string, group bool, title string, members ...model.User) *model.Chat {
		key := members[0].ID
		if group {
			key, _ = strconv.ParseInt(id, 10, 64)
		}
		c := &model.Chat{ID: id, LongID: "long-" + id, Key: key, Group: group, Title: title, Members: members,
			Folder: model.FolderInbox, Reads: map[int64]time.Time{SelfID: now}}
		if !group {
			c.AvatarURL = members[0].AvatarURL
		} else {
			c.Admins = []string{"9001", members[0].IGID}
		}
		b.chats[id] = c
		return c
	}
	say := func(c *model.Chat, ago time.Duration, from int64, text string, more ...func(*model.Message)) string {
		b.nextID++
		m := model.Message{ID: fmt.Sprintf("mid.%d", b.nextID), ChatID: c.ID, SenderID: from, SenderName: "Robin Vale", Time: now.Add(-ago), Text: text}
		if u, ok := c.Member(from); ok {
			m.SenderName = u.Display()
		}
		for _, f := range more {
			f(&m)
		}
		b.msgs[c.ID] = append(b.msgs[c.ID], m)
		c.Activity = m.Time
		return m.ID
	}
	with := func(a ...model.Attachment) func(*model.Message) { return func(m *model.Message) { m.Attachments = a } }
	reply := func(id, name, text string) func(*model.Message) {
		return func(m *model.Message) { m.ReplyID, m.ReplyName, m.ReplyText = id, name, text }
	}
	react := func(rs ...model.Reaction) func(*model.Message) { return func(m *model.Message) { m.Reactions = rs } }

	maya := add("101", false, "", p[0])
	lines := []string{"Did you see the forecast?", "Clear until Sunday, apparently.", "Then we should go up early.",
		"I can drive if you bring coffee.", "Deal. The good thermos this time.", "Ha, the other one leaked everywhere.",
		"Which trail were you thinking of?", "The long one along the ridge. It's about 14 km, but mostly flat once you're past the first climb, and there's a hut halfway where we can stop for lunch."}
	for i := range 120 {
		from := int64(2)
		if i%3 == 1 {
			from = SelfID
		}
		say(maya, time.Duration(200-i)*47*time.Minute, from, lines[i%len(lines)])
	}
	first := say(maya, 3*time.Hour, 2, "Made it to the top! Look at this", react(model.Reaction{UserID: SelfID, Emoji: "😍"}))
	say(maya, 3*time.Hour-time.Minute, 2, "", with(picture(1, 1080, 720)))
	say(maya, 2*time.Hour, SelfID, "That's *gorgeous*. Wish I was there", reply(first, "Maya Lind", "Made it to the top! Look at this"), func(m *model.Message) { m.Edits = 1 })
	say(maya, 100*time.Minute, 2, "", with(model.Attachment{Kind: model.KindShare, Title: "alpine.diaries", Subtitle: "Five ridge walks you can do in a day", TargetID: "77",
		Link: "https://www.instagram.com/reel/demo/", PreviewURL: "demo:///reel?seed=9&w=640&h=800", Width: 640, Height: 800}))
	say(maya, 95*time.Minute, 2, "", with(model.Attachment{Kind: model.KindVoice, URL: "demo:///voice-1?seed=1&ms=14000", DurationMS: 14000}))
	say(maya, 12*time.Minute, SelfID, "Listening to this on repeat 😂 are you back on _Thursday_? `ls -la` ~never mind~")
	say(maya, 4*time.Minute, 2, "Thursday evening! Dinner?")
	maya.Unread, maya.Pinned = true, true
	maya.Reads[SelfID] = now.Add(-10 * time.Minute)

	trip := add("202", true, "Lisbon in May ✈️", p[1], p[2], p[3])
	say(trip, 30*time.Hour, 3, "", func(m *model.Message) { m.System, m.Text = true, "Tomasz named the group Lisbon in May ✈️" })
	say(trip, 29*time.Hour, 3, "I found three flats. The second one has a terrace")
	say(trip, 28*time.Hour, 4, "Terrace. Obviously terrace.", react(model.Reaction{UserID: SelfID, Emoji: "👍"}, model.Reaction{UserID: 5, Emoji: "👍"}, model.Reaction{UserID: 3, Emoji: "😂"}))
	say(trip, 27*time.Hour, 5, "", with(picture(3, 800, 1100), picture(4, 1000, 1000)))
	say(trip, 26*time.Hour, SelfID, "@jun_park can you book it? I'll send you my part")
	say(trip, 50*time.Minute, 4, "Booked! Confirmation:\n> Rua da Bica 12\n> 14 to 19 May")
	trip.Reads[3], trip.Reads[5] = now, now.Add(-40*time.Minute)

	noor := add("103", false, "", p[3])
	say(noor, 5*time.Hour, 5, "Rough cut, tell me what you think", with(model.Attachment{Kind: model.KindVideo, URL: "demo:///video", PreviewURL: "demo:///still?seed=6&w=1280&h=720", Width: 1280, Height: 720}))
	say(noor, 4*time.Hour, 5, "", with(model.Attachment{Kind: model.KindNotice, Title: "View-once photo. Open it in the Instagram app."}))
	say(noor, 3*time.Hour, 5, "", with(animated(5)))
	say(noor, 170*time.Minute, SelfID, "", with(model.Attachment{Kind: model.KindVoice, URL: "demo:///voice-2?seed=2&ms=5000", DurationMS: 5000}))
	noor.Unread = true
	noor.Reads[SelfID] = now.Add(-24 * time.Hour)

	eli := add("104", false, "", p[4])
	say(eli, 50*time.Hour, 6, "Here's the function:\n```\nfunc main() {\n    fmt.Println(\"hi\")\n}\n```")
	say(eli, 49*time.Hour, SelfID, "Ship it")
	eli.Muted = true

	aya := add("105", false, "", p[5])
	say(aya, 72*time.Hour, 7, "明日は何時に会いますか？楽しみにしています！🎉👨‍👩‍👧")
	say(aya, 71*time.Hour, SelfID, "19時でどう？")
	say(aya, 70*time.Hour, 7, "", with(model.Attachment{Kind: model.KindSticker, URL: "demo:///sticker?seed=12&w=240&h=240", Width: 240, Height: 240, Name: "waving cat"}))

	coffee := add("106", false, "", p[6])
	say(coffee, 6*time.Hour, 8, "Hi! You won our giveaway. Can we have your address to send the beans?")
	coffee.Folder, coffee.Unread = model.FolderRequests, true

	for i := range 24 {
		u := person(int64(100+i), fmt.Sprintf("friend.%02d", i+1), fmt.Sprintf("Friend %02d", i+1))
		c := add(fmt.Sprint(300+i), false, "", u)
		say(c, time.Duration(100+20*i)*time.Hour, u.ID, "See you around!")
		if i >= 12 {
			b.extra = append(b.extra, *c)
		}
	}
	for _, c := range b.chats {
		msgs := b.msgs[c.ID]
		c.Snippet = msgs[len(msgs)-1].Summary()
	}
}

// --- Controls for tests

// Fail makes every following request return err; nil makes them work again.
func (b *Backend) Fail(err error) {
	b.mu.Lock()
	b.fail = err
	b.mu.Unlock()
}

func (b *Backend) Calls() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.calls)
}

func (b *Backend) Emit(ev backend.Event) { b.events <- ev }

func (b *Backend) call(ctx context.Context, name string) error {
	if b.Delay > 0 {
		select {
		case <-time.After(b.Delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, name)
	b.used++
	return b.fail
}

// --- backend.Backend

func (b *Backend) Events() <-chan backend.Event { return b.events }
func (b *Backend) Close()                       {}
func (b *Backend) EnableTyping(bool)            {}

func (b *Backend) RequestStats() (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used, 150
}

func (b *Backend) Connect(ctx context.Context) error {
	b.ctx = ctx
	b.events <- backend.StateChanged{State: backend.StateConnecting}
	if err := b.call(ctx, "connect"); err != nil {
		return err
	}
	b.events <- backend.Self{User: model.User{ID: SelfID, IGID: "9001", Username: "robin.vale", Name: "Robin Vale"}}
	b.mu.Lock()
	var list []model.Chat
	for id, c := range b.chats {
		if !slices.ContainsFunc(b.extra, func(x model.Chat) bool { return x.ID == id }) {
			list = append(list, c.Clone())
		}
	}
	b.mu.Unlock()
	b.events <- backend.ChatList{Chats: list, More: true}
	b.events <- backend.StateChanged{State: backend.StateConnected}
	if !b.Quiet {
		go b.visitors()
	}
	return nil
}

const pageSize = 20

func (b *Backend) page(id string, end int) backend.Page {
	msgs := b.msgs[id]
	start := max(0, end-pageSize)
	return backend.Page{Messages: slices.Clone(msgs[start:end]), Cursor: strconv.Itoa(start), More: start > 0}
}

func (b *Backend) OpenChat(ctx context.Context, chat model.Chat) (model.Chat, backend.Page, error) {
	if err := b.call(ctx, "open "+chat.ID); err != nil {
		return chat, backend.Page{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.chats[chat.ID]
	if c == nil {
		return chat, backend.Page{}, errors.New("this chat isn't available")
	}
	return c.Clone(), b.page(chat.ID, len(b.msgs[chat.ID])), nil
}

func (b *Backend) History(ctx context.Context, chat model.Chat) (backend.Page, error) {
	if err := b.call(ctx, "history "+chat.ID); err != nil {
		return backend.Page{}, err
	}
	end, err := strconv.Atoi(chat.Cursor)
	if err != nil {
		return backend.Page{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.page(chat.ID, end), nil
}

func (b *Backend) MoreChats(ctx context.Context) ([]model.Chat, bool, error) {
	if err := b.call(ctx, "more chats"); err != nil {
		return nil, true, err
	}
	return b.extra, false, nil
}

func (b *Backend) send(ctx context.Context, name string, chat model.Chat, m model.Message) (backend.Sent, error) {
	if err := b.call(ctx, name+" "+chat.ID); err != nil {
		return backend.Sent{}, err
	}
	b.mu.Lock()
	s := backend.Sent{}
	if chat.Draft {
		c := chat.Clone()
		c.ID, c.LongID, c.Draft = strconv.FormatInt(500+chat.Key, 10), "long-"+strconv.FormatInt(500+chat.Key, 10), false
		b.chats[c.ID] = &c
		s.ChatID = c.ID
		chat = c
	}
	b.nextID++
	m.ID, m.ChatID, m.SenderID, m.SenderName, m.Time = fmt.Sprintf("mid.%d", b.nextID), chat.ID, SelfID, "Robin Vale", time.Now()
	b.msgs[chat.ID] = append(b.msgs[chat.ID], m)
	s.ID, s.Time = m.ID, m.Time
	b.mu.Unlock()
	if !b.Quiet && len(chat.Members) > 0 {
		go b.answer(chat, m)
	}
	return s, nil
}

var answers = []string{"Sounds good! 🙌", "Haha, no way", "Give me five minutes", "*Yes.* Absolutely yes", "Let me check and get back to you"}

// receive stores a message from someone else.
func (b *Backend) receive(chatID string, who model.User, text string, media []model.Attachment) model.Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	m := model.Message{ID: fmt.Sprintf("mid.%d", b.nextID), ChatID: chatID, SenderID: who.ID, SenderName: who.Display(),
		Time: time.Now(), Text: text, Attachments: media}
	b.msgs[chatID] = append(b.msgs[chatID], m)
	return m
}

func (b *Backend) answer(chat model.Chat, to model.Message) {
	who := chat.Members[0]
	steps := []struct {
		wait time.Duration
		ev   func() backend.Event
	}{
		{time.Second, func() backend.Event { return backend.ReadUpTo{ChatID: chat.ID, UserID: who.ID, Time: time.Now()} }},
		{time.Second, func() backend.Event { return backend.Typing{LongChatID: chat.LongID, UserIGID: who.IGID, On: true} }},
		{2 * time.Second, func() backend.Event {
			b.mu.Lock()
			n := b.nextID
			b.mu.Unlock()
			text := answers[n%len(answers)]
			return backend.MessageAdded{Message: b.receive(chat.ID, who, text, nil)}
		}},
		{time.Second, func() backend.Event {
			return backend.ReactionSet{ChatID: chat.ID, MessageID: to.ID, Reaction: model.Reaction{UserID: who.ID, Emoji: "❤"}}
		}},
	}
	for _, s := range steps {
		select {
		case <-time.After(s.wait):
			b.events <- s.ev()
		case <-b.ctx.Done():
			return
		}
	}
}

func (b *Backend) SendText(ctx context.Context, chat model.Chat, out backend.Outgoing) (backend.Sent, error) {
	return b.send(ctx, "send", chat, model.Message{OTID: out.OTID, Text: out.Text, ReplyID: out.ReplyTo})
}

func (b *Backend) SendMedia(ctx context.Context, chat model.Chat, m backend.Media) (backend.Sent, error) {
	return b.send(ctx, "media", chat, model.Message{OTID: m.OTID, ReplyID: m.ReplyTo})
}

func (b *Backend) Stickers(ctx context.Context) ([]model.StickerPack, error) {
	var packs []model.StickerPack
	for p, name := range []string{"Cats", "Weather"} {
		pack := model.StickerPack{Name: name}
		for i := range 8 {
			pack.Stickers = append(pack.Stickers, model.Sticker{ID: fmt.Sprint(p*10 + i), Name: fmt.Sprintf("%s %d", name, i+1),
				URL: fmt.Sprintf("demo:///sticker-%d?seed=%d&w=240&h=240", p*10+i, 20+p*10+i)})
		}
		packs = append(packs, pack)
	}
	return packs, b.call(ctx, "stickers")
}

func (b *Backend) SendSticker(ctx context.Context, chat model.Chat, id, replyTo, otid string) (backend.Sent, error) {
	return b.send(ctx, "sticker", chat, model.Message{OTID: otid, ReplyID: replyTo})
}

func (b *Backend) Edit(ctx context.Context, _ model.Chat, id, _ string) error {
	return b.call(ctx, "edit "+id)
}
func (b *Backend) Unsend(ctx context.Context, _ model.Chat, id string) error {
	return b.call(ctx, "unsend "+id)
}
func (b *Backend) React(ctx context.Context, _ model.Chat, id, emoji string, remove bool) error {
	return b.call(ctx, fmt.Sprintf("react %s %s %v", id, emoji, remove))
}
func (b *Backend) MarkRead(ctx context.Context, c model.Chat, id string, _ time.Time) error {
	return b.call(ctx, "read "+c.ID+" "+id)
}
func (b *Backend) SetTyping(ctx context.Context, c model.Chat, on bool) error {
	return b.call(ctx, fmt.Sprintf("typing %s %v", c.ID, on))
}
func (b *Backend) AcceptRequest(ctx context.Context, c model.Chat) error {
	return b.call(ctx, "accept "+c.ID)
}
func (b *Backend) DeleteChat(ctx context.Context, c model.Chat) error {
	return b.call(ctx, "delete "+c.ID)
}
func (b *Backend) LeaveGroup(ctx context.Context, c model.Chat) error {
	return b.call(ctx, "leave "+c.ID)
}
func (b *Backend) Mute(ctx context.Context, c model.Chat, on bool) error {
	return b.call(ctx, fmt.Sprintf("mute %s %v", c.ID, on))
}
func (b *Backend) Pin(ctx context.Context, c model.Chat, on bool) error {
	return b.call(ctx, fmt.Sprintf("pin %s %v", c.ID, on))
}
func (b *Backend) Rename(ctx context.Context, c model.Chat, title string) error {
	return b.call(ctx, "rename "+c.ID+" "+title)
}
func (b *Backend) SetPhoto(ctx context.Context, c model.Chat, data []byte) error {
	return b.call(ctx, fmt.Sprintf("photo %s %v", c.ID, data != nil))
}
func (b *Backend) AddMember(ctx context.Context, c model.Chat, u model.User) error {
	return b.call(ctx, "add "+c.ID+" "+u.Username)
}
func (b *Backend) RemoveMember(ctx context.Context, c model.Chat, u model.User) error {
	return b.call(ctx, "remove "+c.ID+" "+u.Username)
}
func (b *Backend) Block(ctx context.Context, u model.User, on bool) error {
	return b.call(ctx, fmt.Sprintf("block %s %v", u.Username, on))
}

func (b *Backend) Search(ctx context.Context, query string) ([]model.User, error) {
	if err := b.call(ctx, "search "+query); err != nil {
		return nil, err
	}
	var out []model.User
	for _, u := range b.people {
		if strings.Contains(strings.ToLower(u.Username+" "+u.Name), strings.ToLower(query)) {
			out = append(out, u)
		}
	}
	return out, nil
}

func (b *Backend) StartDM(ctx context.Context, u model.User) (model.Chat, error) {
	return model.Chat{ID: "draft:" + strconv.FormatInt(u.ID, 10), Key: u.ID, Members: []model.User{u}, AvatarURL: u.AvatarURL,
		Activity: time.Now(), Folder: model.FolderInbox, Synced: true, Draft: true}, b.call(ctx, "dm "+u.Username)
}

func (b *Backend) CreateGroup(ctx context.Context, users []model.User) (model.Chat, error) {
	if err := b.call(ctx, "group"); err != nil {
		return model.Chat{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	id := strconv.Itoa(b.nextID)
	c := &model.Chat{ID: id, LongID: "long-" + id, Key: int64(b.nextID), Group: true, Members: users, Activity: time.Now(),
		Admins: []string{"9001"}, Folder: model.FolderInbox}
	b.chats[id] = c
	return c.Clone(), nil
}

func (b *Backend) ResolveShare(ctx context.Context, a model.Attachment) (string, model.Kind, error) {
	return a.PreviewURL, model.KindImage, b.call(ctx, "share "+a.TargetID)
}

func (b *Backend) FetchMedia(_ context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	w, _ := strconv.Atoi(q.Get("w"))
	h, _ := strconv.Atoi(q.Get("h"))
	seed, _ := strconv.Atoi(q.Get("seed"))
	switch {
	case strings.HasPrefix(u.Path, "/voice"):
		ms, _ := strconv.Atoi(q.Get("ms"))
		return voice(seed, ms), nil
	case strings.HasPrefix(u.Path, "/video"):
		return video()
	case strings.HasPrefix(u.Path, "/anim"):
		return animation(seed, w)
	case w == 0 || h == 0:
		return nil, errors.New("nothing here")
	}
	var out bytes.Buffer
	err = png.Encode(&out, paint(seed, w, h, strings.HasPrefix(u.Path, "/sticker")))
	return out.Bytes(), err
}

// paint draws hills under a sun, or a round face for stickers.
func paint(seed, w, h int, sticker bool) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	hue := float64(seed*67%360) / 360 * 2 * math.Pi
	shade := func(light, shift float64) color.RGBA {
		ch := func(o float64) uint8 { return uint8(255 * light * (0.62 + 0.38*math.Cos(hue+shift+o))) }
		return color.RGBA{ch(0), ch(2.1), ch(4.2), 255}
	}
	fw, fh := float64(w), float64(h)
	for y := range h {
		for x := range w {
			fx, fy := float64(x)/fw, float64(y)/fh
			if sticker {
				d := math.Hypot(fx-.5, fy-.5)
				eye := math.Min(math.Hypot(fx-.35, fy-.4), math.Hypot(fx-.65, fy-.4))
				mouth := fy > .55 && math.Abs(math.Hypot(fx-.5, fy-.5)-.25) < .025
				if d < .46 && (eye < .05 || mouth) {
					img.SetRGBA(x, y, color.RGBA{30, 30, 40, 255})
				} else if d < .46 {
					img.SetRGBA(x, y, shade(1, 0))
				}
				continue
			}
			c := shade(1-.45*fy, fy)
			if math.Hypot((fx-.72)*fw/fh, fy-.27) < .1 {
				c = color.RGBA{255, 240, 200, 255}
			}
			for i := range 3 {
				fi := float64(i)
				if fy > .5+fi*.15+.09*math.Sin(fx*(5+fi*3)+float64(seed)+fi) {
					c = shade(.6-fi*.17, 1+fi)
				}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}
