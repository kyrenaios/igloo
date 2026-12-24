# About dialog

**Why:** some charm, plus proper credit to the projects igloo builds on.

**What:** `A` outside the message box (listed in `?` help) opens About:

- An animated, colourful ASCII igloo: snow drifts, the doorway flickers warmly,
  pastel aurora colours ripple over the ice. It animates only while About is open.
- Version, copyright, AGPL-3.0-or-later, no warranty, unofficial notice.
- "Open source components (N)", toggled by Tab, Enter or a click. Shows a
  scrolling list of name, version and licence. A library without a licence
  file says so.
- In small windows the igloo gives way so the text still fits.

**Version:** starts at 0.1.0, kept in one place, also printed by `igloo --version`.

**Approaches**

- Component list stored in the app, with a test comparing it with the libraries
  really built in (picked): works offline and can't go stale unnoticed.
- Reading Go's build information at run time: names and versions, no licences.
- Full licence texts: more complete for distributing binaries, but bulky. Not
  chosen; can be added later.

**Not included:** full licence texts, release tagging.
