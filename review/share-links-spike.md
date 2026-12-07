# Spike: share links on the relay's web page

Issue #265, step 1 of `one-share-2-plan.md` (on branch
`t3/share-plan-2`, PR #275).

## The answer in short

- **Any share can have a `relay/s/…` link with no relay change.** The
  relay's `/s/` door, its web page, the secret in the `#` and the
  browser's host-key check already work for any `serve` share, not only
  for `linkhost`'s. The relay never looks at what the share is. The
  relay on picard does not need to be redeployed for step 2.
- **The work is in kakel, not the relay.** A saved share today gives a
  browser guest an empty page: kakel never tells the share's guests
  what the share holds (`SetShareView`), never lets them open a
  terminal (`Screens`), and does not ask them their name (`Named`).
- **The web client shows one window.** With a share of two windows, the
  panes of the second window are listed but never shown, on a desktop
  or a phone. Decision 4 needs `guestconn` to carry every window, and
  `guestview` to show them.
- **Sizes:** #266 (step 2) is **L**. #268 (step 4) is **M**.

The experiment is on branch `t3/share-links-spike-experiment`
(`relay/spike_test.go`, commit b34d82ff). It is not for merging.

## 1. How a share is reached at `relay/s/…`

### How a window link does it today

A window link (`app/windowlink.go`, `linkhost`) does five things:

1. **Registers a place on the relay.** `relay.ListenShare` registers a
   new share id (`relay.NewShareID`, 26 characters) with a token of its
   own and the hash of the web client (`bundle`). The relay keeps it at
   `relay/s/<id>/` (`relay/shares.go` `serveShare`). If the relay lacks
   that web client, `Upload` sends it (`PutBundle`).
2. **Hands the relay's streams to serve through a `LinkDoor`.**
   `ShareListener` is a `net.Listener`: each guest the relay joins is a
   stream. `linkhost.Host.Serve` wraps it in `serve.LinkDoor(ln,
   "link-N")`, so a caller through it reaches that one share and
   nothing else: not remote access, and not the code.
3. **Makes a one-time link.** `serve.Server.NewLink(share, 15 min)`
   gives a `serve.LinkSecret`: 16 random bytes that make a sign-in key,
   and the first 16 bytes of the SHA-256 of serve's host key. It is
   written as 43 characters after the `#`, so the browser never sends
   it to the relay. `relay.NewShareLink(relay, id, secret)` writes the
   whole link.
4. **The browser checks the host key itself.** `guestconn.Dial` checks
   the host key against the hash in the secret
   (`LinkSecret.HostKeyCallback`). The relay cannot stand in for the
   host, as it does not hold the host key. No `known_hosts` is used.
5. **Tells serve what the guest sees.** `linkhost.Host.Publish` calls
   `SetShareView` (host name, panes with titles, kinds and sizes,
   folder, how long the guest is kept), `SetLayout`, `SetTheme` and
   `SetScope`. `linkhost` also gives serve `Screens` (the terminals the
   guest may open), `Ask`, and marks the share `Named`.

### The SSH user name does not name the share

The issue asked about "the share named in the SSH user name". The
guest does not name it. `guestconn.Dial` signs in as `serve.BackUser`
(or `KeptUser`) with two keys: its own, and the link's. serve finds the
share from the link's key (`serve/share.go` `doorFor`: `s.links[wire]`),
and the `LinkDoor` holds it to that share. A guest coming back after a
lost connection signs in again as `BackUser` with its own key, which
the seat knows. So nothing in the user name has to change for saved
shares, and the page needs no share id beyond the relay's `<id>`.

### What the experiment showed

`TestSpikeSavedShareAtSlashS` sets up a plain `serve` share, of the
kind `app/shares.go` runs, behind a relay `/s/` place with a
`LinkDoor`. A guest dials it with `guestconn`, as the web page does.
The host has two windows: window 1 with `p1` and `p2`, window 2 with
`p3`. The share's scope is `p1` and `p3`.

| Share set up as | Asked about | Host name | Panes listed | Panes in the layout |
| --- | --- | --- | --- | --- |
| Today's saved share (no view, not Named) | `""` | `""` | none | `p1` |
| Named, with a `ShareView` | `"bob"` | `anna` | `p1 p3` | `p1` |
| Everything as a share (nil scope), Named, with a view | `"bob"` | `anna` | `p1 p2 p3` | `p1 p2` |

In every case the guest got in by the link, at `/s/<id>/#<secret>`,
with `Via` = `link`. So:

- The relay path, the link, the fragment and the host-key check work
  for a saved share as they are.
- Without a `ShareView`, the guest is in but sees nothing.
- Without `Named`, the host is asked about a guest with no name.
- Only the first window's layout reaches the page (see part 2).
- Everything can take links if remote access's server lists it as a
  `serve.Share` whose scope is nil (everything).

The existing test `TestAShareLinkThroughTheRelayLandsOnServe`
(`relay/toserve_test.go`) already proves the same for a `ShareDoor`,
behind a proxy like Caddy on picard.

### What has to change

**`relay/`: nothing.** No protocol change and no new door. Optional:
the relay's own error words still say "shared windows" ("the relay has
as many shared windows as it takes"). Changing words would mean a
redeploy; it can wait. Window links already reach `serve` through
picard today, so picard has what a share needs. Step 2 should pass
`Serve: true` to `ListenShare` (window links do not), so a relay too
old to say each guest's address is named plainly (`ErrUpdateRelay`).

**`serve/`: one small change.** `Share.Named` makes callers by a link
*and* by the code say their name (`serve/share.go`, `seatLocked`:
`unnamed := sh.Named && d.via != ViaPerson`). A saved share has a code.
kakel's Connect to Another kakel signs in by the code and never calls
`Join`, so a Named saved share would leave it waiting. serve needs
"Named for links only": either a new field (say `NamedLinks`) or
`Named` read as links only. `linkhost` shares have no code, so the
second is safe for them. Tests for both kinds of caller.

**`guestconn/`: nothing for step 2.** It already dials any share by a
link. Step 4 changes it (part 2).

**`app/`: most of the work.**

1. **A `/s/` place per share.** When a share has One-time links on and
   a relay ticked, run a `relay.ListenShare` beside today's
   `relay.Listen` (the code), and serve it through
   `serve.LinkDoor(ln, sh.ID)` on the shares' server. Keep the `/s/` id
   and its token in `share_codes.json` beside the code, so the id stays
   the same across restarts and pauses.
   - One place per share, not per link. A guest's page comes back to
     the same `/s/<id>/` after a lost connection, so the place has to
     last as long as any seat. Per share, it simply lasts while the
     share is on.
   - Off (decision 5) closes the listener and does **not** call
     `ShareListener.End`. The relay then keeps the id for its owner:
     2 minutes as a live share (`graceFor`), then 24 hours as a past
     one that the same token may take back (`pastFor`). After that, the
     id is free and is registered again as new. Only Remove Share…
     calls `End`.
   - The web client bundle and its upload are what window links use
     today (`a.links.bundle`, `PutBundle`); share them.
2. **New Link writes the `/s/` link.** `newShareLink` makes
   `relay.NewShareLink(relayURL, shareID, secret.String())` instead of
   `shareKeyLink`. `parseShareKeyLink` stays, so Connect to Another
   kakel still reads the old `#code/share/secret` form for one release.
3. **Tell each share's guests what it holds.** For every live share,
   call `SetShareView(sh.ID, …)` whenever panes, titles, sizes, focus
   or folders change: the same work `sharedState` and `tellLink` do for
   a window link (`app/windowlink.go`), but over the share's picked
   panes in any window. serve already cuts the view down to each
   client's own panes.
4. **Let guests open terminals.** Neither server's config
   (`serveConfig` in `app/serving.go`) sets `Screens`. Add it, checked
   against the client's scope, as `windowLink.open` does.
5. **Ask by name.** Mark saved shares Named for links (the serve change
   above). `askAboutGuest` should then show the name the guest gave
   (`c.Guest()`), not only `c.Name`.
6. **Everything.** Add a `serve.Share{ID: settings.EverythingID, Ask:
   true, Named: true}` to remote access's server only while it has One-
   time links, give it a `/s/` place and a `LinkDoor`, and have
   `scopeFor` return nil (everything) for it. Its `ShareView` lists
   every pane. The warning beside New Link: "This link lets whoever
   opens it use this whole computer as you."
7. **Open in kakel needs nothing new.** The page's Open in kakel button
   makes `kakel://join?link=…` (`relay/kakellink.go`); kakel joins it
   with `guestconn` (`app/joined.go`), the same as a window link, and
   the panes land in Machines › Shared with you. That works as soon as
   3 to 5 are done. One small gap: "Arrange like host" there reads
   only the first window's layout (`app/joinedpanes.go`
   `arrangeLikeHost`).

## 2. The web client and a share of several windows

### What it does today

- **serve sends every window.** `app/serveview.go` `servedLayout`
  publishes one `serve.WindowLayout` per kakel window, and serve sends a
  scoped client the windows that hold its panes, numbered from 0. The
  kakel client that joins by the code reads all of them, and the
  `Snapshot` (`Opens`) it uses is per window too.
- **`guestconn` keeps the first.** `Session.state` (`guestconn/session.go`)
  takes `w.Layout()[0]` only, with the comment "A window shared by a
  link is one window". `State` has one `Layout`, one `Room` and one
  `Cell`. `State.Panes` still lists the panes of every window.
- **`guestview` shows what the layout holds.** `flow.look` reads the
  layout and calls `dock.Layout.Mend`, which drops panes it does not
  know but never adds missing ones. A pane listed but not in window 0's
  layout is never shown. Only when the layout is empty does it fall back
  to one row of tabs with every pane (`oneGroup`).
- **The page is one dock window.** `windowPage` has one `dock.Dock`
  (`guestlook.LayoutWindow`). The #227 arrange work (`arrange`, `mend`,
  `rearrange`, `arrangeLikeHost` in `guestview/window.go`) works inside
  that one window. "Picture" mode draws the host's one window whole, at
  the host's `Room` and `Cell`. On a phone (`narrow`) every pane of the
  layout goes into one group, one at a time.
- **Everything has never reached a browser:** it has no link today.

So a share of panes from two windows shows the first window's panes
only, on a desktop and on a phone. Everything would show the first
window only.

### What decision 4 needs

1. **`serve`:** add a window title to `serve.WindowLayout` (for the
   switcher's labels). The field is JSON, so older clients ignore it.
2. **`guestconn`:** `State.Windows`, one entry per window, each with its
   layout, room, cell and title. Keep `Layout`, `Room` and `Cell` as the
   first window's, so `app/joined.go` and other readers keep working.
3. **`guestview`, desktop:** give the dock one tree with each host
   window as its own branch (a row of the windows, each with its own
   tabs). The #227 arrange code then works unchanged, as it already
   works on one `dock.Layout`. New windows join the row as they open,
   which the layout update already brings. Picture mode stays for a
   share of one window; with more, the page fills itself ("loose"), as
   it does when the host's window is too large to read.
4. **`guestview`, phone:** `narrow` groups panes by window instead of
   one group of all. A window switcher in the bar moves between them.
   It should be a gunim widget (Segmented or a menu, from the gunim#543
   work), animated as the rest of the page is: the next window slides
   in as the last slides out.
5. **Tests:** headless Chrome at desktop and phone sizes, as #227's
   (`webclient/arrange_test.go`, `guestview/arrange_test.go`): two
   windows shown, a new window appearing, the switcher.

The alternative, a dock with several `dock.Window`s and a switcher on
every size, would need gunim's dock to show one window of several in
one place. That is more gunim work, for a desktop that has room to show
both anyway.

## 3. Sizes

### #266, step 2: Every share's link is a `/s/` link — **L**

Why L and not M:

- It touches three servers' paths: the shares' server, remote access's
  server for Everything, and the shares' relay places.
- Telling guests what a share holds (`SetShareView`) is new for saved
  shares, and has to follow every change of panes, titles, sizes,
  focus and folders across windows. `sharedState` in `windowlink.go`
  covers one window and can be reused only in part.
- `Screens` is missing from both servers' config.
- The serve change (Named for links only) needs its own tests.
- The done-when wants a browser test (headless Chrome) and an Open in
  kakel test, besides unit tests.

It could be split in two PRs if review wants smaller ones: saved shares
first (M), then Everything's links and its warning (S).

No relay change is needed, so the user does not have to update picard
for this step. The issue's line "The relay on picard is updated by the
user" can be dropped, unless the relay's own words are changed too.

### #268, step 4: The web client shows every window — **M**

Why M:

- `guestconn` and `serve` change by a few fields each.
- On a desktop, putting each window in its own branch of one tree lets
  the #227 arrange code stand as it is.
- The phone switcher is new UI, but small, from gunim's widgets.
- Chrome tests at two sizes follow #227's.

It grows to L if the switcher widget is not yet in gunim when the step
starts and has to be added there first, or if the desktop should show
one window at a time with a switcher too.

## Risks

- **A stable `/s/` id is a door for anyone who ever saw a link.** After
  the link is spent, the page still reaches the share's `LinkDoor`, which
  lets in the share's people, live links and seats coming back, and
  nothing else. That is no wider than the share's own port, and the
  relay paces joins (20 at once, then one every 2 seconds per share).
- **Relay limits.** One relay place joins 16 streams at most
  (`mostJoined`), and serve's default is 16 seats a share
  (`MostSeats`). A busy share sits at both limits at once. Fine for now;
  worth a test.
- **Named and the code.** If the serve change is missed, a Named saved
  share stops kakels that join by the code. The serve change has to
  land first, in the same PR.
- **Everything by link is everything.** Its seat has a nil scope, so
  the guest reaches every pane, new ones too, and may type wherever the
  share lets. The warning and Ask me each time are what stand in the
  way; the link must never skip Ask.
- **Old guests.** A kakel too old for serve opening a `/s/` link is
  told to update by the `LinkDoor`, as for window links today. Old web
  pages cached in a browser come from the relay's bundle, which the
  host uploads, so they match the host.
- **Step 3 depends on this.** Window links go once Share this window…
  makes a share with a `/s/` link, so step 2 has to cover a share of
  one window as well as `linkhost` does today, including `Lasting` and
  guest-set sizes.
