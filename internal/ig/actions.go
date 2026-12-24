package ig

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.mau.fi/mautrix-meta/pkg/instameow"
	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
	"go.mau.fi/mautrix-meta/pkg/messagix/httpclient"
	"go.mau.fi/mautrix-meta/pkg/messagix/responses"
	"go.mau.fi/mautrix-meta/pkg/messagix/useragent"
	"go.mau.fi/util/jsontime"

	"igloo/internal/backend"
	"igloo/internal/model"
)

// do runs one request with a deadline and readable errors.
func do[T any](ctx context.Context, b *Backend, fn func(context.Context, *instameow.Client) (T, error)) (T, error) {
	var zero T
	cli, err := b.client()
	if err != nil {
		return zero, err
	}
	ctx, cancel := withTimeout(b.log.WithContext(ctx))
	defer cancel()
	v, err := fn(ctx, cli)
	if err != nil {
		return zero, b.fail(err)
	}
	return v, nil
}

// run is do for requests without a useful answer.
func run[T any](ctx context.Context, b *Backend, fn func(context.Context, *instameow.Client) (T, error)) error {
	_, err := do(ctx, b, fn)
	return err
}

func runErr(ctx context.Context, b *Backend, fn func(context.Context, *instameow.Client) error) error {
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (struct{}, error) { return struct{}{}, fn(ctx, cli) })
}

func (b *Backend) selfID() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.self.ID
}

func (b *Backend) OpenChat(ctx context.Context, chat model.Chat) (model.Chat, backend.Page, error) {
	resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.ThreadInfoResponse, error) {
		return cli.GetThread(ctx, slidetypes.MakeGetThreadInfoRequest(chat.ID))
	})
	if err != nil {
		return chat, backend.Page{}, err
	} else if resp == nil || resp.ThreadInfo.AsIGDirectThread == nil {
		return chat, backend.Page{}, errors.New("this chat isn't available")
	}
	t := resp.ThreadInfo.AsIGDirectThread
	out := convertChat(t, b.selfID())
	b.markKnown(out.ID)
	var page backend.Page
	page.Messages, page.Cursor, page.More = convertPage(t.SlideMessages, out.ID)
	return out, page, nil
}

func (b *Backend) History(ctx context.Context, chat model.Chat) (backend.Page, error) {
	if chat.Cursor == "" {
		return backend.Page{}, nil
	}
	resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.PaginateMessagesResponse, error) {
		return cli.PaginateMessages(ctx, &slidetypes.PaginateMessagesRequest{
			AfterCursor: &chat.Cursor, ThreadID: chat.ID, FirstN: 20, InitialMessagePageCount: 20,
		})
	})
	if err != nil {
		return backend.Page{}, err
	} else if resp == nil || resp.ThreadInfo.AsIGDirectThread == nil {
		return backend.Page{}, errors.New("Instagram returned no messages")
	}
	var page backend.Page
	page.Messages, page.Cursor, page.More = convertPage(resp.ThreadInfo.AsIGDirectThread.Messages, chat.ID)
	return page, nil
}

func (b *Backend) MoreChats(ctx context.Context) ([]model.Chat, bool, error) {
	b.mu.Lock()
	cursor := b.inboxCursor
	b.mu.Unlock()
	if cursor == "" {
		// After resuming there's no cursor, so begin from the first page again.
		resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.MailboxResponse, error) {
			return cli.GetMailbox(ctx)
		})
		if err != nil {
			return nil, true, err
		} else if resp.GetMailbox() == nil {
			return nil, true, errors.New("Instagram returned no chats")
		}
		return b.chatPage(resp.Mailbox.ThreadsByFolder)
	}
	resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.PaginateMailboxResponse, error) {
		return cli.PaginateMailbox(ctx, slidetypes.MakePaginateMailboxRequest(b.selfID(), cursor, "INBOX", nil))
	})
	if err != nil {
		return nil, true, err
	} else if resp == nil || resp.Mailbox == nil {
		return nil, true, errors.New("Instagram returned no chats")
	}
	return b.chatPage(resp.Mailbox.ThreadsByFolder)
}

func (b *Backend) chatPage(list slidetypes.Edged[slidetypes.Node[slidetypes.WrappedThreadInfo]]) ([]model.Chat, bool, error) {
	b.mu.Lock()
	b.inboxCursor = list.PageInfo.EndCursor
	b.mu.Unlock()
	return b.convertThreads(list), list.PageInfo.HasNextPage && list.PageInfo.EndCursor != "", nil
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func sent(m slidetypes.SentMessage) (backend.Sent, error) {
	if m.ID == "" {
		return backend.Sent{}, errors.New("Instagram didn't confirm the message")
	}
	return backend.Sent{ID: m.ID, Time: m.TimestampMS.Time}, nil
}

func (b *Backend) SendText(ctx context.Context, chat model.Chat, out backend.Outgoing) (backend.Sent, error) {
	req := &slidetypes.SendTextRequest{
		OfflineThreadingID: out.OTID, ReplyToMessageID: optional(out.ReplyTo),
		Text: slidetypes.SensitiveString{Value: out.Text}, SendAttribution: ptr("igd_web_chat_tab:in_thread"),
	}
	req.Mentions, req.Commands = findMentions(out.Text, chat)
	for _, m := range req.Mentions {
		req.MentionedUserIDs = append(req.MentionedUserIDs, strconv.FormatInt(m.FBID, 10))
	}
	if !chat.Draft {
		req.IGThreadIGID = &chat.ID
	} else if len(chat.Members) == 1 && chat.Members[0].IGID != "" {
		req.RecipientIGIDs = []string{chat.Members[0].IGID}
	} else {
		return backend.Sent{}, errors.New("don't know who to send this to")
	}
	resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.SendTextResponse, error) {
		return cli.SendMessage(ctx, req)
	})
	if err != nil {
		return backend.Sent{}, err
	}
	s, err := sent(resp.GetMessage())
	if err != nil || !chat.Draft {
		return s, err
	}
	ids, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*instameow.ThreadIGIDs, error) {
		return cli.FetchThreadID(ctx, chat.Key)
	})
	if err == nil {
		s.ChatID = ids.ShortID
	}
	return s, nil // the message is sent; its live event also brings in the chat
}

func (b *Backend) SendMedia(ctx context.Context, chat model.Chat, m backend.Media) (backend.Sent, error) {
	cli, err := b.client()
	if err != nil {
		return backend.Sent{}, err
	}
	upload := &httpclient.MercuryUploadMedia{Filename: m.Name, MimeType: m.MIME, MediaData: m.Data, IsVoiceClip: m.Voice}
	if m.Voice && len(m.Waveform) > 0 && m.DurationMS > 0 {
		upload.WaveformData = &httpclient.WaveformData{
			Amplitudes: m.Waveform, SamplingFrequency: max(1, (len(m.Waveform)*1000+m.DurationMS/2)/m.DurationMS),
		}
	}
	upCtx, cancel := context.WithTimeout(b.log.WithContext(ctx), 5*time.Minute)
	defer cancel()
	id, err := cli.GetHTTP().SendInstagramRUploadRequest(upCtx, upload)
	if err != nil {
		return backend.Sent{}, fmt.Errorf("upload failed: %w", b.fail(err))
	}
	resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.SendMediaResponse, error) {
		return cli.SendMedia(ctx, &slidetypes.SendMediaRequest{
			AttachmentFBID: strconv.FormatInt(id, 10), ThreadID: chat.ID,
			OfflineThreadingID: m.OTID, ReplyToMessageID: optional(m.ReplyTo),
		})
	})
	if err != nil {
		return backend.Sent{}, err
	}
	return sent(resp.GetMessage())
}

func (b *Backend) Stickers(ctx context.Context) ([]model.StickerPack, error) {
	resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.StickerTrayResponse, error) {
		return cli.GetStickerTray(ctx)
	})
	if err != nil {
		return nil, err
	}
	var packs []model.StickerPack
	for _, s := range resp.Data.Sections.Edges {
		if s.Node == nil {
			continue
		}
		pack := model.StickerPack{Name: s.Node.Title}
		for _, e := range s.Node.Stickers.Edges {
			if e.Node == nil {
				continue
			}
			st := model.Sticker{ID: e.Node.ID, Name: e.Node.AltText}
			if e.Node.AnimatedInfo != nil && e.Node.AnimatedInfo.WebP != nil {
				st.URL = e.Node.AnimatedInfo.WebP.URL
			}
			pack.Stickers = append(pack.Stickers, st)
		}
		if len(pack.Stickers) > 0 {
			packs = append(packs, pack)
		}
	}
	return packs, nil
}

func (b *Backend) SendSticker(ctx context.Context, chat model.Chat, stickerID, replyTo, otid string) (backend.Sent, error) {
	resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.SendStoreStickerResponse, error) {
		return cli.SendStoreSticker(ctx, &slidetypes.SendStoreStickerRequest{
			Data: slidetypes.StoreStickerData{StickerID: stickerID},
			SendData: slidetypes.StickerSendData{
				ThreadID: chat.ID, OfflineThreadingID: otid, ReplyToMessageID: optional(replyTo),
			},
		})
	})
	if err != nil {
		return backend.Sent{}, err
	}
	return sent(resp.GetMessage())
}

func (b *Backend) Edit(ctx context.Context, chat model.Chat, messageID, text string) error {
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.EditMessageResponse, error) {
		return cli.EditMessage(ctx, &slidetypes.EditMessageRequest{
			ThreadID: chat.ID, Body: slidetypes.SensitiveString{Value: text},
			OfflineThreadingID: backend.NewOTID(), TargetMessageID: messageID,
		})
	})
}

func (b *Backend) Unsend(ctx context.Context, chat model.Chat, messageID string) error {
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.UnsendMessageResponse, error) {
		return cli.UnsendMessage(ctx, &slidetypes.UnsendMessageRequest{
			MessageID: messageID, SendData: slidetypes.SendData{ThreadID: chat.LongID},
		})
	})
}

func (b *Backend) React(ctx context.Context, chat model.Chat, messageID, emoji string, remove bool) error {
	status := slidetypes.ReactionStatusCreated
	if remove {
		status = slidetypes.ReactionStatusDeleted
	}
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.SendReactionResponse, error) {
		return cli.SendReaction(ctx, &slidetypes.CreateReactionRequest{Input: slidetypes.ReactionInput{
			Emoji: emoji, MessageID: messageID, ReactionStatus: status, ThreadID: chat.ID,
		}})
	})
}

func (b *Backend) MarkRead(ctx context.Context, chat model.Chat, messageID string, at time.Time) error {
	req := slidetypes.MarkReadRequest{
		Metadata: slidetypes.MarkReadMetadata{IGThreadIGID: chat.LongID},
		Data:     slidetypes.MarkReadData{MessageID: messageID, ItemID: ptr("")},
	}
	if err := run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.MarkReadResponse, error) {
		return cli.MarkRead(ctx, &req)
	}); err != nil {
		return err
	}
	// The website always follows up with this second request.
	req.Data.ItemID = nil
	req.Data.MessageTimestampMS = jsontime.UnixMilliString{Time: at}
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.MarkReadValidationResponse, error) {
		return cli.MarkReadValidation(ctx, &req)
	})
}

func (b *Backend) SetTyping(ctx context.Context, chat model.Chat, typing bool) error {
	return runErr(ctx, b, func(ctx context.Context, cli *instameow.Client) error { return cli.SetTyping(ctx, chat.ID, typing) })
}

func (b *Backend) AcceptRequest(ctx context.Context, chat model.Chat) error {
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.AcceptMessageRequestResponse, error) {
		return cli.AcceptMessageRequest(ctx, &slidetypes.AcceptMessageRequestRequest{ThreadID: chat.ID, OfflineThreadingID: backend.NewOTID()})
	})
}

func (b *Backend) DeleteChat(ctx context.Context, chat model.Chat) error {
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.DeleteThreadResponse, error) {
		return cli.DeleteThread(ctx, &slidetypes.DeleteThreadRequest{ThreadID: chat.ID})
	})
}

func (b *Backend) LeaveGroup(ctx context.Context, chat model.Chat) error {
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.LeaveThreadResponse, error) {
		return cli.LeaveGroup(ctx, &slidetypes.LeaveThreadRequest{ThreadID: chat.ID})
	})
}

func (b *Backend) Mute(ctx context.Context, chat model.Chat, muted bool) error {
	seconds := 0
	if muted {
		seconds = -1
	}
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.MuteThreadResponse, error) {
		return cli.MuteThread(ctx, &slidetypes.MuteThreadRequest{ThreadID: chat.ID, MuteSeconds: seconds, OfflineThreadingID: backend.NewOTID()})
	})
}

func (b *Backend) Pin(ctx context.Context, chat model.Chat, pinned bool) error {
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.PinThreadResponse, error) {
		return cli.PinThread(ctx, &slidetypes.PinThreadRequest{ThreadID: chat.ID, Pin: pinned})
	})
}

func (b *Backend) Rename(ctx context.Context, chat model.Chat, title string) error {
	return runErr(ctx, b, func(ctx context.Context, cli *instameow.Client) error { return cli.EditGroupTitle(ctx, chat.ID, title) })
}

func (b *Backend) SetPhoto(ctx context.Context, chat model.Chat, data []byte) error {
	return runErr(ctx, b, func(ctx context.Context, cli *instameow.Client) error {
		if data == nil {
			return cli.RemoveGroupAvatar(ctx, chat.ID)
		}
		return cli.EditGroupAvatar(ctx, chat.ID, data)
	})
}

var errNoIGID = errors.New("Instagram hasn't told us this person's user ID")

func (b *Backend) AddMember(ctx context.Context, chat model.Chat, user model.User) error {
	if user.IGID == "" {
		return errNoIGID
	}
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.AddMembersResponse, error) {
		return cli.AddMembers(ctx, slidetypes.MakeAddMembersRequest(chat.ID, user.IGID))
	})
}

func (b *Backend) RemoveMember(ctx context.Context, chat model.Chat, user model.User) error {
	if user.IGID == "" {
		return errNoIGID
	}
	return run(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.RemoveMemberResponse, error) {
		return cli.RemoveMember(ctx, &slidetypes.RemoveMemberRequest{ThreadID: chat.ID, UserIGID: user.IGID})
	})
}

func (b *Backend) Block(ctx context.Context, user model.User, blocked bool) error {
	if user.IGID == "" {
		return errNoIGID
	}
	return runErr(ctx, b, func(ctx context.Context, cli *instameow.Client) error {
		return cli.SetUserBlocked(ctx, user.IGID, blocked)
	})
}

func (b *Backend) Search(ctx context.Context, query string) ([]model.User, error) {
	resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.SearchResponse, error) {
		return cli.SearchUsers(ctx, query)
	})
	if err != nil {
		return nil, err
	}
	var users []model.User
	for _, r := range resp.Data.Results {
		if r != nil && r.InteropMessagingUserFBID != 0 {
			users = append(users, model.User{ID: r.InteropMessagingUserFBID, IGID: r.PK, Username: r.Username, Name: r.FullName, AvatarURL: r.ProfilePicURL})
		}
	}
	return users, nil
}

func (b *Backend) StartDM(ctx context.Context, user model.User) (model.Chat, error) {
	cli, err := b.client()
	if err != nil {
		return model.Chat{}, err
	}
	fetchCtx, cancel := withTimeout(b.log.WithContext(ctx))
	defer cancel()
	ids, err := cli.FetchThreadID(fetchCtx, user.ID)
	if errors.Is(err, instameow.ErrThreadNotFound) {
		return model.Chat{ID: "draft:" + strconv.FormatInt(user.ID, 10), Key: user.ID, Members: []model.User{user},
			AvatarURL: user.AvatarURL, Activity: time.Now(), Folder: model.FolderInbox, Synced: true, Draft: true}, nil
	} else if err != nil {
		return model.Chat{}, b.fail(err)
	}
	chat, _, err := b.OpenChat(ctx, model.Chat{ID: ids.ShortID})
	return chat, err
}

func (b *Backend) CreateGroup(ctx context.Context, users []model.User) (model.Chat, error) {
	ids := make([]string, len(users))
	for i, u := range users {
		ids[i] = strconv.FormatInt(u.ID, 10)
	}
	resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*slidetypes.CreateGroupResponse, error) {
		return cli.CreateGroup(ctx, &slidetypes.CreateGroupRequest{RecipientFBIDs: ids, OfflineThreadingID: backend.NewOTID()})
	})
	if err != nil {
		return model.Chat{}, err
	} else if resp.Data.ID == "" {
		return model.Chat{}, errors.New("Instagram didn't create the group")
	}
	b.markKnown(resp.Data.ID)
	chat, _, err := b.OpenChat(ctx, model.Chat{ID: resp.Data.ID})
	return chat, err
}

var shortcodeRegex = regexp.MustCompile(`/(?:reel|p)/([a-zA-Z0-9_-]+)/?`)

func (b *Backend) ResolveShare(ctx context.Context, a model.Attachment) (string, model.Kind, error) {
	link, err := url.Parse(a.Link)
	if err != nil {
		return "", "", err
	}
	var item *responses.Items
	if isStory(a.Link) {
		id, reel := path.Base(link.Path), link.Query().Get("reel_id")
		resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*responses.ReelInfoResponse, error) {
			return cli.FetchReel(ctx, []string{reel}, id)
		})
		if err != nil {
			return "", "", err
		}
		for _, it := range resp.Reels[reel].Items {
			if it != nil && it.Pk.String() == id {
				item = &it.Items
			}
		}
	} else {
		code := ""
		if m := shortcodeRegex.FindStringSubmatch(link.Path); m != nil {
			code = m[1]
		}
		resp, err := do(ctx, b, func(ctx context.Context, cli *instameow.Client) (*responses.FetchMediaResponse, error) {
			return cli.FetchMedia(ctx, a.TargetID, code)
		})
		if err != nil {
			return "", "", err
		}
		if len(resp.Items) > 0 {
			item = resp.Items[0]
			child := link.Query().Get("carousel_share_child_media_id")
			for _, sub := range item.CarouselMedia {
				if sub != nil && (child == "" || strings.Contains(sub.ID, child)) {
					item = sub
					break
				}
			}
		}
	}
	if item == nil {
		return "", "", errors.New("this isn't available any more")
	}
	best, _, _, _ := responses.BestURL(item.VideoVersions, item.ImageVersions2)
	if best == "" {
		return "", "", errors.New("this isn't available any more")
	}
	if len(item.VideoVersions) > 0 {
		return best, model.KindVideo, nil
	}
	return best, model.KindImage, nil
}

func cdnRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 3 || req.URL.Scheme != "https" || !isCDN(req.URL.Hostname()) {
		return errors.New("media redirected somewhere unexpected")
	}
	return nil
}

const maxDownload = 200 << 20

// FetchMedia downloads from Instagram's media servers. It never sends cookies.
func (b *Backend) FetchMedia(ctx context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !isCDN(u.Hostname()) {
		return nil, errors.New("this media isn't on Instagram's servers")
	}
	b.mu.Lock()
	client := b.cdn
	b.mu.Unlock()
	if client == nil {
		return nil, errors.New("not connected yet")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range map[string]string{
		"Accept": "image/avif,image/webp,*/*", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Site": "cross-site",
		"User-Agent": useragent.UserAgent, "sec-ch-ua": useragent.SecCHUserAgent, "sec-ch-ua-platform": useragent.SecCHPlatform,
	} {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, friendly(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound {
		return nil, errors.New("this media link has expired")
	} else if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the media server answered %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if err == nil && len(data) > maxDownload {
		return nil, errors.New("this file is too large")
	}
	return data, err
}
