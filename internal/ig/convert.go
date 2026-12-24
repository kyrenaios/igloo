package ig

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"

	"igloo/internal/model"
)

func convertUser(u *slidetypes.User) model.User {
	id := u.ID
	if id == "" {
		id = u.PK
	}
	return model.User{
		ID: u.InteropMessagingUserFBID, IGID: id, Username: u.Username, Name: u.FullName, AvatarURL: u.ProfilePicURL,
	}
}

func convertChat(t *slidetypes.ThreadInfo, self int64) model.Chat {
	c := model.Chat{
		ID: t.ID, LongID: t.ThreadID, Key: t.ThreadKey, Group: t.IsGroup || len(t.Users) > 1,
		Admins: t.AdminUserIDs, Folder: t.SystemFolder, Activity: t.LastActivityTimestampMS.Time,
		Reads: map[int64]time.Time{},
	}
	if c.Group {
		c.Title = t.ThreadTitle
		c.AvatarURL = t.ThreadImageURL
	}
	for _, u := range t.Users {
		if u != nil && u.InteropMessagingUserFBID != self {
			c.Members = append(c.Members, convertUser(u))
		}
	}
	if !c.Group && len(c.Members) == 1 {
		c.AvatarURL = c.Members[0].AvatarURL
	}
	if t.IsMuted != nil {
		c.Muted = *t.IsMuted
	}
	if t.IsPin != nil {
		c.Pinned = *t.IsPin
	}
	for _, r := range t.SlideReadReceipts {
		c.Reads[r.ParticipantFBID] = r.WatermarkTimestampMS.Time
	}
	lastFromSelf := false
	if t.SlideMessages != nil && len(t.SlideMessages.Edges) > 0 {
		if m := t.SlideMessages.Edges[0].Node; m != nil {
			lastFromSelf = m.SenderFBID == self
			conv := convertMessage(m, c.ID)
			c.Snippet = conv.Summary()
			if c.Snippet == "" {
				c.Snippet = m.IGDSnippet
			}
		}
	}
	read, known := c.Reads[self]
	c.Unread = t.MarkedAsUnread || (known && !lastFromSelf && read.Before(c.Activity))
	return c
}

// convertPage turns a page that lists the newest message first into display order.
func convertPage(msgs *slidetypes.SlideMessages, chatID string) (out []model.Message, cursor string, more bool) {
	if msgs == nil {
		return nil, "", false
	}
	for i := len(msgs.Edges) - 1; i >= 0; i-- {
		if m := msgs.Edges[i].Node; m != nil {
			out = append(out, convertMessage(m, chatID))
		}
	}
	return out, msgs.PageInfo.EndCursor, msgs.PageInfo.HasNextPage
}

func convertMessage(m *slidetypes.Message, chatID string) model.Message {
	out := model.Message{
		ID: m.ID, ChatID: chatID, OTID: m.OfflineThreadingID, SenderID: m.SenderFBID, Time: m.TimestampMS.Time,
		ReplyID: m.RepliedToMessageID, Edits: len(m.SlideEditHistory), Forwarded: m.IGDIsForwarded,
	}
	if m.Sender != nil {
		out.SenderName = convertUser(&m.Sender.UserDict).Display()
		if m.Sender.UserDict.FullName == "" && m.Sender.Name != "" {
			out.SenderName = m.Sender.Name
		}
	}
	if r := m.RepliedToMessage; r != nil {
		quoted := convertMessage(r, chatID)
		out.ReplyText = quoted.Summary()
		out.ReplyName = quoted.SenderName
	}
	for _, r := range m.Reactions {
		if r != nil && r.Reaction != "" {
			out.Reactions = append(out.Reactions, convertReaction(r))
		}
	}
	convertContent(m, &out)
	if out.Text == "" && len(out.Attachments) == 0 {
		title := m.IGDSnippet
		if title == "" {
			title = "Unsupported message"
		}
		out.Attachments = []model.Attachment{{Kind: model.KindNotice, Title: title}}
	}
	return out
}

func convertReaction(r *slidetypes.Reaction) model.Reaction {
	return model.Reaction{UserID: r.SenderFBID, Emoji: r.Reaction, LogID: r.LogMessageID}
}

func convertContent(m *slidetypes.Message, out *model.Message) {
	add := func(a model.Attachment) { out.Attachments = append(out.Attachments, a) }
	switch c := m.Content.Content.(type) {
	case *slidetypes.MessageContentText:
		out.Text = c.TextBody
	case *slidetypes.MessageContentAdminText:
		out.System = true
		var b strings.Builder
		for _, f := range c.TextFragments {
			b.WriteString(f.Plaintext)
		}
		out.Text = b.String()
		if out.Text == "" {
			out.Text = m.IGDSnippet
		}
	case *slidetypes.MessageContentImage:
		for _, a := range c.Attachments {
			add(photoOrVideo(a, model.KindImage))
		}
	case *slidetypes.MessageContentVideo:
		for _, a := range c.Videos {
			add(photoOrVideo(a, model.KindVideo))
		}
	case *slidetypes.MessageContentMultiMedia:
		for _, a := range c.Attachments {
			add(photoOrVideo(a, ""))
		}
	case *slidetypes.MessageContentRavenImage:
		add(viewOnce(c.Attachment, c.ViewMode, model.KindImage))
	case *slidetypes.MessageContentRavenVideo:
		add(viewOnce(c.Attachment, c.ViewMode, model.KindVideo))
	case *slidetypes.MessageContentAudio:
		for _, a := range c.AudioAttachments {
			if a != nil {
				add(model.Attachment{Kind: model.KindVoice, URL: a.AttachmentCDNURL, DurationMS: a.PlayableDurationMS})
			}
		}
	case *slidetypes.MessageContentFile:
		if c.Attachment != nil {
			add(model.Attachment{Kind: model.KindFile, URL: c.Attachment.AttachmentCDNURL, Name: c.FileName})
		}
	case *slidetypes.MessageContentAnimatedMedia:
		for _, a := range c.AnimatedMedia {
			if a == nil {
				continue
			}
			att := model.Attachment{Kind: model.KindGIF, URL: a.AttachmentMP4URL, PreviewURL: a.AttachmentWebpURL,
				Width: a.PreviewWidth, Height: a.PreviewHeight, Name: a.AltText}
			if a.IsSticker {
				att.Kind = model.KindSticker
			}
			if att.PreviewURL == "" {
				att.PreviewURL = a.PreviewCDNURL
			}
			if att.URL == "" {
				att.URL = att.PreviewURL
			}
			add(att)
		}
	case *slidetypes.MessageContentSticker:
		add(model.Attachment{Kind: model.KindSticker, URL: c.PreviewURL, Name: c.AltText, Width: c.PreviewWidth, Height: c.PreviewHeight})
	case *slidetypes.MessageContentMusicSticker:
		add(model.Attachment{Kind: model.KindVoice, URL: c.AudioTrack.Web30SPreviewDownloadURL, PreviewURL: c.PreviewURL,
			Title: c.AudioTrack.Title, Subtitle: c.AudioTrack.DisplayArtist, Link: webLink(c.AttributionLink)})
	case *slidetypes.MessageContentXMA:
		out.Text = c.XMATextBody
		if c.XMA != nil {
			add(convertShare(c.XMA))
		}
	case *slidetypes.MessageContentPoll:
		add(model.Attachment{Kind: model.KindNotice, Title: "Poll: " + c.Question + " (open Instagram to vote)"})
	case *slidetypes.MessageContentAIRichResponse:
		out.Text = c.UnifiedResponse
	case *slidetypes.MessageContentAISearchResponse:
		out.Text = c.MessageTextBody
	default:
		out.Text = m.TextBody
	}
}

func photoOrVideo(a *slidetypes.Attachment, kind model.Kind) model.Attachment {
	if a == nil {
		return model.Attachment{Kind: model.KindNotice, Title: "Attachment unavailable"}
	}
	if kind == "" {
		kind = model.KindImage
		if a.DashManifest != "" || strings.HasSuffix(urlPath(a.AttachmentCDNURL), ".mp4") {
			kind = model.KindVideo
		}
	}
	out := model.Attachment{Kind: kind, URL: a.AttachmentCDNURL, PreviewURL: a.PreviewCDNURL, Width: a.PreviewWidth, Height: a.PreviewHeight}
	if out.URL == "" {
		out.URL = a.AttachmentCDNFallbackURL
	}
	if out.PreviewURL == "" {
		out.PreviewURL = a.PreviewCDNFallbackURL
	}
	return out
}

func viewOnce(a *slidetypes.Attachment, mode slidetypes.RavenViewMode, kind model.Kind) model.Attachment {
	if a != nil && (a.AttachmentCDNURL != "" || a.PreviewCDNURL != "") && mode == slidetypes.RavenViewModeKeepInChat {
		return photoOrVideo(a, kind)
	}
	return model.Attachment{Kind: model.KindNotice, Title: "View-once " + map[model.Kind]string{
		model.KindImage: "photo", model.KindVideo: "video"}[kind] + ". Open it in the Instagram app."}
}

func convertShare(x *slidetypes.XMAContent) model.Attachment {
	a := model.Attachment{
		Kind: model.KindLink, Title: firstOf(x.TitleText, x.XMATitle, x.HeaderTitleText),
		Subtitle: firstOf(x.SubtitleText, x.CaptionBodyText, x.HeaderSubtitleText), Quote: x.EyebrowText,
		Link: webLink(x.TargetURL), TargetID: x.TargetID,
	}
	if a.Title == x.HeaderTitleText && a.Subtitle == a.Title {
		a.Subtitle = ""
	}
	img := x.PreviewImage
	if img == nil {
		img = x.XMAPreviewImage
	}
	if img != nil {
		a.PreviewURL, a.Width, a.Height = firstOf(img.URL, img.FallbackURL), img.Width, img.Height
	}
	if (a.TargetID != "" && a.TargetID != "0") || isStory(a.Link) {
		a.Kind = model.KindShare
	} else {
		a.TargetID = ""
	}
	return a
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func urlPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Path
}

// webLink unwraps Instagram's redirect links and returns "" for anything that isn't a web page.
func webLink(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if h := strings.ToLower(u.Hostname()); h == "l.instagram.com" || h == "l.facebook.com" {
		if inner, err := url.Parse(u.Query().Get("u")); err == nil && inner.Host != "" {
			u = inner
		}
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return u.String()
}

var digits = regexp.MustCompile(`^[0-9]+$`)

func isStory(link string) bool {
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return (h == "instagram.com" || strings.HasSuffix(h, ".instagram.com")) &&
		strings.HasPrefix(u.Path, "/stories/") && digits.MatchString(path.Base(u.Path))
}

var mentionRegex = regexp.MustCompile(`@([A-Za-z0-9._]*[A-Za-z0-9_])`)

// findMentions locates @username and @everyone. Offsets count UTF-16 units, as Instagram expects.
func findMentions(text string, chat model.Chat) (mentions []slidetypes.InputMention, commands []slidetypes.InputCommand) {
	for _, m := range mentionRegex.FindAllStringSubmatchIndex(text, -1) {
		if m[0] > 0 && !strings.ContainsAny(text[m[0]-1:m[0]], " \n\t(*_~") {
			continue // part of an email address or similar
		}
		name := text[m[2]:m[3]]
		offset := len(utf16.Encode([]rune(text[:m[0]])))
		length := m[1] - m[0]
		if chat.Group && strings.EqualFold(name, "everyone") {
			commands = append(commands, slidetypes.InputCommand{Offset: offset, Length: length, Type: "EVERYONE", UserOrThreadFBID: chat.Key})
			continue
		}
		for _, u := range chat.Members {
			if u.Username != "" && strings.EqualFold(u.Username, name) {
				mentions = append(mentions, slidetypes.InputMention{Offset: offset, Length: length, FBID: u.ID})
			}
		}
	}
	return
}
