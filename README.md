# igloo

A fullscreen terminal app for Instagram direct messages.

![igloo in demo mode, with the chat list, a conversation and its details](screenshot.png)

- Photos, GIFs and stickers right in the terminal, with kitty graphics or
  coloured blocks
- Voice messages, videos, replies, reactions, edits, mentions and formatting
- Group chats, message requests, read receipts, typing and notifications
- Adapts to any window size, with keyboard and mouse
- Limits its requests, and stops at the first sign of trouble with your account

igloo is unofficial and not connected to Instagram or Meta. Instagram may
restrict accounts that use unofficial apps, so use it at your own risk.

Want a look first? `igloo --demo` uses a pretend account.

## Install

```
go build -o ~/.local/bin/igloo .
```

## Log in

Log in to instagram.com in your browser and export its cookies in any of
these formats:

- JSON, as a `{"name": "value"}` object
- JSON, as the list that cookie extensions make
- a Netscape HTTP cookie file, often called `cookies.txt`

Then:

```
igloo import cookies.txt   # or cookies.json
igloo check      # optional: connect once, say whether it worked, and quit
igloo
```

You stay logged in between runs. Delete the exported file afterwards, since
anyone who has it can use your account. Logging out in that browser also ends
the app's session.

For one run, `--no-typing` and `--no-receipts` turn those off. For good, press
`,` in the app to change the settings, which are saved in
`~/.config/igloo/config.toml`. There you can also hide the sender and message in
desktop notifications, and ring the terminal bell for new messages. The file has
a few more options.

## Where things are kept

- **Cookies:** `~/.local/state/igloo/session.json`. The file isn't encrypted,
  but only your user can read it (mode 600, in a mode 700 folder). Leave it out
  of backups and synced folders.
- **Messages:** `messages.db` in the same folder. **Not encrypted**, but only
  your user can read it. Pictures are in `~/.cache/igloo`, also unencrypted.
- **Log:** `igloo.log` in the same folder, without cookies or messages.

Importing cookies for a different account clears the old account's messages.

## If Instagram objects

On a rate limit, a security check or a logout, the app stops, says why, and
never reconnects by itself. Fix it in your browser before starting it again.

## Demo

```
igloo --demo
```

The demo uses a pretend account. It never contacts Instagram, reads no cookies,
and deletes everything when you quit. People answer when you write to them, and
others write to you every 15 to 30 seconds.

Add `--images blocks` to draw pictures as coloured blocks instead of using kitty
graphics.

Press `?` for all keys (`F1` while writing).

## Groups

To create a group, press `Ctrl+N`, search for people with Enter and mark each of
them with Tab. You can search again to find more. `Ctrl+G` then creates the group
straight away.

In a group, type `@` to choose someone to tag from a list.

## Pictures

Press `Ctrl+V` while writing to paste a copied picture. It waits in the message
box, where you can add text: Enter sends both, Esc removes the picture. `Ctrl+T`
sends files instead.

## Request limit

To protect your account, the app sends at most 150 requests an hour. The counter
at the bottom right shows how many are used. Above 80% (120), read receipts are
skipped to save requests for messages: the status bar then says "receipts
paused", and a message appears each time one is skipped. Those chats look read
here but stay unread on Instagram. At the limit, sending fails until older
requests are over an hour old.

## Needs

- Go 1.26 or newer to build
- `mpv` for videos, GIFs and voice messages
- `ffmpeg` for recording and converting, and for the demo's video
- `wl-clipboard` (Wayland) or `xclip` (X11) for pasting pictures
- `notify-send` for desktop notifications

## License

AGPL-3.0-or-later. Instagram access uses the client from
[mautrix-meta](https://github.com/mautrix/meta).

Press `A` in the app for its version, its license and the open source components
it uses. `igloo --version` prints just the version.
