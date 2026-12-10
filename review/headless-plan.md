# Plan: headless kakel

Asked for on 9 December 2026. Milestone "Headless kakel", issues #308–#315.

Run kakel on a Linux server with no screen. Open tabs there from kakel
on the laptop. Close the lid, come back later, and carry on where you
left off, even if the server's kakel was updated or restarted in
between.

Each step below is one pull request: the work, a review by an agent
that did not write it, fixes, CI green on Linux and on Windows (run
`windows.yml` by hand on the branch), then merge. gunim changes go to
gunim first and are pinned by merge hash.

## Decisions (9 December 2026)

- Shells on the server outlive a restart or update of the server's
  kakel, from the start. A small holder process keeps the terminals,
  the way tmux does.
- Only `kakel -serve` uses the holder in this milestone. The desktop
  kakel keeps starting its shells itself.
- The laptop reaches the server through the relay by default. A
  direct port is optional.
- Closing a tab in the server's window ends its shell on the server.
- Server first: the steps are built in the order below.
- For your own key, the server keeps your seat until you leave on
  purpose. Shells end only when they exit, or when you close their
  tab.
- Step 0 first: try today's kakel on a server and write down what
  breaks. Done. See below.

## Step 0: what today's kakel does

`e2e/headless_test.go` (`TestServerKeepsShellsWhileLidIsClosed`)
plays the user's day with two real kakels and a relay on private Xvfb
displays. Run it with:

    KAKEL_E2E_HEADLESS=1 systemd-run --user --scope -q -p MemoryMax=6G -p MemorySwapMax=0 \
      go test -tags e2e ./e2e -run TestServerKeepsShells -count=1 -v -timeout 25m

What it found:

1. **kakel needs a display.** It runs under Xvfb. With no system tray
   it opens an ordinary window.
2. **Idle CPU is high with no GPU.** 17–20% of a core with nobody
   connected, and 81–86% while a laptop shows one of the server's
   panes. It is all Mesa software rendering (`llvmpipe` threads), drawing
   a window nobody sees. Memory in use is 330–390 MB.
3. **Everything cannot turn on until a key is added.**
   `app/serving.go:456`. The laptop's public key must reach the server
   first.
4. **SIGTERM is not handled.** `main.go:104` catches only SIGINT, so
   `systemctl stop` kills kakel at once.
5. **A lid-close shorter than about 2 minutes 20 seconds goes
   unnoticed.** That is the relay's ping (`relay/alive.go`). The same
   pane works on waking.
6. **A longer one needs a click.** The laptop shows "Connection lost"
   with Reconnect. It does not reconnect by itself. The box can show
   raw websocket text ("failed to get reader: … broken pipe").
7. **Reconnect leaves dead tabs.** Panes are rebound only for saved
   shares: `again.rejoin = a.mshares[name] != nil` at
   `app/windows.go:608`. The shell on the server is still alive. Close
   the dead tab, then click the pane on the server's card, and it is
   back with its `$X`.
8. **The laptop forgets the server when it restarts.** Nothing is saved
   to Machines. You type the code again, then find your shell on the
   card by its title.
9. **Every connect opens a new shell on the server** ("bash 2",
   "bash 3"), though USAGE.md says connecting opens nothing.
10. **A server restart ends every shell.** Everything comes back on by
   itself, with the same code, within 0.5 s.

What already works: Everything through the relay, the trust check, the
server keeping the shells while the laptop is away, and Everything
turning on again at start.

## The steps

### 1. The goal as a test (#308)

Land `e2e/headless_test.go` and its small e2e-only additions
(`app/e2e.go`: `serving` and `kakels` in `/state`). It runs only with
`KAKEL_E2E_HEADLESS=1`. It asserts the
user's day, so it fails today. Each step below turns part of it green.
The milestone is done when it passes, with the server started as
`kakel -serve` and restarted in the middle.

### 2. gunim: a headless driver (#309)

A `driver/headless` in gunim that runs an app with no display and no
GPU. Windows are laid out and their animations step, so sizes and
state are right, but nothing is painted. Frames run only when
something changed, never on a timer when idle. The clipboard is kept
in memory. There is no tray. `gunim.MainWith(ctx, headless.New(), fn)`
runs as `gunim.Main` does.

### 3. `kakel -serve` (#310)

kakel on the headless driver, as a service:

- Everything on through the relay. `-relay URL` picks one, and the
  default relay otherwise. `-port N` listens on a port as well.
- The first kakel in: with no key allowed yet, it prints a one-time
  code. The kakel that joins with it has its key added to Everything.
  `-allow key.pub` adds a key directly.
- It prints the link, the code and the host key's fingerprint.
- SIGTERM and SIGHUP end it cleanly (the desktop kakel too).
- `kakel -serve -install` writes a systemd user unit and says to run
  `loginctl enable-linger`.
- Idle CPU near zero.
- USAGE.md gets "Running kakel on a server".

### 4. The terminal holder (#311)

A small process, `kakel -hold`, one per user, owns the PTYs and the
shells. kakel starts its shells through it, over a Unix socket in its
private folder. When kakel ends, the holder and the shells stay. When
kakel starts, it finds what the holder holds and brings the panes back
with their screen and scrollback.

- The holder runs kakel's `vt` itself. It hands a screen over in the
  format serve already sends to clients of other versions, so a newer
  kakel can read an older holder's screens.
- The socket protocol is small, versioned, and kept stable: a holder
  from an older kakel serves a newer one.
- Linux and macOS. Windows is out of this milestone.
- On in `-serve`. On the desktop kakel it is off for now.

### 5. The server keeps its tabs (#312)

The server saves its windows, tabs and splits as they change, and
restores them after a restart, joined to the held terminals. The
laptop opens the server as a window arranged like the server's, and a
new tab opened there is made in the server's window. So whichever
computer joins later finds the same tabs.

Closing a tab in that window ends its shell on the server, asking
first while a program runs, as closing a tab in tmux does. Closing the
whole window leaves the server's tabs as they are. (Decided 9 December
2026.)

This step turned out to be three, so #312 was split on 10 December
2026:

- **#322: the server keeps its tabs across a restart.** kakel -serve
  writes its windows' splits and tabs to `tabs.json` beside the
  holder, each tab named by its shell's ID there. At start it opens
  them again around the shells the holder kept.
- **#323: a window on the laptop that is the server's window.**
- **#324: closing a tab in that window ends its shell.**

Decided 10 December 2026:

- The server's card in Machines gets "Open Window". It lists the
  server's windows, and the user opens the ones they want. Opening
  single panes from the card still works as before.
- The mirror is live both ways. Tabs, splits, tab order and moves,
  made on either side, change the server's arrangement. Each change
  animates in on the other side.
- Panes can be dragged across the window's edge both ways. A server
  pane dragged out becomes an ordinary pane on the laptop. It leaves
  the server's arrangement, and its shell keeps running. A local pane
  dragged in stays on this laptop only.
- The window's title starts with the server's name. A thin edge in
  the server's colour runs round the window, and fades in as it opens.
- Close Pane on a server pane in an ordinary laptop window leaves its
  shell running, as before. Only Close Tab in the server's own window
  ends it.

### 6. Reconnect by itself, and reattach (#313)

After a drop, the laptop reconnects by itself, quietly, retrying with
backoff, and at once when the computer wakes or its network changes.
Every pane it had open is joined back to the same pane on the server:
no dead tabs, no "Connection lost" box for a server you own. The pane
says "Reconnecting…" while it waits. The server keeps the seat for
your own key until you leave. The box, where it still shows, says what
happened in words, not websocket text.

### 7. The laptop remembers the server (#314)

Joining a server's Everything saves it in Machines (type kakel, its
relay and code, or its address). When the laptop's kakel starts, the
windows it had on the server open again. Connecting opens the server's
tabs as they were, and a new shell only when the server has none.

### 8. Updating the holder without ending shells (#315)

A newer kakel updates the holder too, and the shells do not notice.
Until then, an old holder keeps running beside a new kakel.

Decided 10 December 2026: the holder re-executes itself in place, as
the newer kakel, rather than handing its PTYs to a new holder with
`SCM_RIGHTS`. Only a process's parent can read its exit status. After
an `SCM_RIGHTS` handover the shells would pass to init when the old
holder ended, and kakel would lose "Exit N" and "close the pane when
it succeeds". With re-exec, the holder keeps its process and its
children. The PTYs, the socket and the lock pass across the exec, and
each terminal's screen, scrollback and size go in a state file.

## Order

1 → 2 → 3 → 4 → 5 → 6 → 7 → 8. Steps 6 and 7 do not depend on 4 and 5,
and can go earlier if wanted.

From 10 December 2026: #322, then #313 and #314, then #323 and #324,
then #315.
