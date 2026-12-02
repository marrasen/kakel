# Plan: a shared window in your own kakel

Asked for on 2 December 2026. A guest who has kakel installed can open a
share link in it, and work in the share in a kakel window, not the
browser page. The guest page gets an **Open in kakel** button.

Each step below is one pull request: the work, a review by an agent that
did not write it, fixes, CI green on Linux and on Windows (run
`windows.yml` by hand on the branch), then merge.

## What is there already

- `guestview` is the whole guest page (name, wait, window, files, the
  end). It runs on a plain `*gunim.Window`, and its tests run it in a
  native window (`guestview/rig_test.go`).
- `webclient/main.go` is only the browser's half: address, tab storage,
  dial. It is about 130 lines.
- `relay.JoinShare` has a native version (`relay/joinshare.go`).
- `app/windowlink_test.go` already joins a share from native Go through
  a real relay with `guest.Dial`.
- The host decides everything a guest may do. A native guest gets no
  more than the browser page does.

## The one real risk: versions

Today the host sends its own wasm client to the relay, so the two ends
always run the same code. A local kakel can be older or newer than the
host. Both ends now call themselves `SSH-2.0-kakel` (`guest/secret.go`),
and nothing checks a version.

## Steps

### 1. A protocol number (kakel) — done, #207

- A number for what goes over the wire between host and guest, `guest`
  package, bumped by any change to it. Say so in `guest/doc.go`, where a
  change to the wire is described.
- Both ends put it in the SSH version string, as `SSH-2.0-kakel-<n>` or
  similar. A peer that says plain `SSH-2.0-kakel` is a host from before
  this change.
- The guest end refuses a host with another number, or none, with an
  error that `errors.Is` finds (say `guest.ErrOtherVersion`), carrying
  what the host said. The host refuses a guest with another number, and
  the guest is told why, not just cut off.
- The browser client always matches, since the host sends it. Nothing
  changes for it.
- Tests: both ends match; host old (no number); host newer; guest newer.

### 2. The guest window in kakel (kakel) — done, #208

- A share link opens a new top-level kakel window that runs
  `guestview.Run`, with a native `Config`:
  - `Dial`: native `relay.JoinShare` and `guest.Dial`.
  - `Keep`: the key lives with the window, so a lost connection comes
    back. `Lasting` keeps it in a 0600 file in `conf.Private()`, by
    share ID, so the link opened again after a restart comes back in.
    `Clear` removes it.
  - `Name`/`SaveName`: kept in kakel's settings. `About`: "kakel <version>
    on <system>".
  - `Theme`: the user's own kakel theme until the host's arrives.
    `Touch`, `CanFill`, phone keys: off. `Still` as kakel's own motion
    setting says.
  - `Wake`: when the machine wakes or the network comes back, if kakel
    already knows this; otherwise nil.
- The terminals keep the browser's limits: no OSC 52 clipboard, no
  links, no paths, no bell or title outside the window. Copy and paste
  by hand work, with the real clipboard.
- Files: the guest's Files pane works, and a download is saved to disk
  through gunim's native save (check what gunim's desktop drivers do
  for the save API from window-link round 2; fill it in if missing).
- A version mismatch (step 1) shows a page that says so in plain words,
  which kakel is older, and has **Open in browser**, which opens the
  link in the default browser. guestview gets a `Config` hook for this;
  the browser build leaves it nil.
- Closing the window leaves the share, asking first as the page's own
  Leave does.
- Ways in:
  - `kakel <share link>` and `kakel -join <share link>`, handed to the
    kakel already running, as `-files` is;
  - a share link pasted into **Connect to Another kakel…** (as relay
    links are recognised there now);
  - a share link typed or pasted into the launcher and the palette: a
    line "Join shared window on <relay host>".
- The host's approval card shows the guest's About, so the host sees
  "kakel … on Windows". Nothing else changes on the host.
- Everything animates, as kakel's CLAUDE.md says: the window opens as
  kakel's windows do, pages move as guestview's do now.
- Tests: an app test that shares a window and joins it from the native
  guest window through a test relay; the mismatch page; the three ways
  in; the command line hand-off.

### 3. A `kakel://` link opens kakel (gunim, then kakel) — done, gunim install.App.Schemes and #209

- gunim `install`: a way for an app to register URL schemes, beside
  `Folders`. Windows: `HKCU\Software\Classes\<scheme>` with
  `URL Protocol` and `shell\open\command` = `"<exe>" <args…> "%1"`.
  Linux: `MimeType=x-scheme-handler/<scheme>;` in the desktop file and
  `xdg-mime default`. Always on (no offer in the installer), registered
  again with each update as `Folders` is, removed on uninstall. Not on
  macOS. gunim's `WIDGETS.md`/CLAUDE.md rules where they apply, tests,
  `go test ./install/...` and the full gunim gate.
- kakel registers `kakel` with `Args: {"-join"}`. `-join` takes either a
  share link or `kakel://join?link=<percent-encoded share link>`, and
  nothing else: anything else is refused, and logged. The link inside
  must parse with `relay.ParseShareLink` and have a secret.
- A `kakel://` link opens the join page, never joins by itself: the
  guest still types a name and presses Join.
- An install from before this gets the scheme at its next update,
  as `Folders` does.

### 4. Open in kakel on the guest page (kakel) — done, #209

- The join page (the one that asks for a name) has **Open in kakel**,
  shown on desktop Windows and Linux, not on touch devices or macOS.
- It navigates to `kakel://join?link=<the page's own link, secret and
  all, percent-encoded>`. The page then says "Opened in kakel" with
  **Join here instead**. If the page did not lose focus within about two
  seconds, it says kakel may not be installed, with a link to kakel's
  releases, and Join here instead.
- The page does not join while it waits, so the link is still unused
  when kakel gets it.
- guestview gets a `Config` hook (`OpenInKakel func() bool`, or
  similar); the browser build fills it in, the native window leaves it
  nil, so the button never shows in kakel itself.
- Check the relay's page CSP lets the page navigate to `kakel:`. If the
  relay must change, say so in the PR, as picard's relay is updated by
  hand.
- Animated: the button and the "Opened in kakel" state move in as the
  page's other changes do.
- Tests: the button's states in guestview; the URL it makes; in Chrome
  (webclient tests) the button shows and makes the right URL.

### 5. End to end, docs — done, this PR

- A test from the page's link to the native window joined.
- `FEATURES.md`, `USAGE.md`, `CHANGELOG.md`, `WORDING.md` where words
  are new. `GAPS.md`:
  - on Linux, a `kakel://` link's secret is in the command line of the
    kakel that hands it on, which other users of the machine can read
    for that moment; it is used up once the guest joins;
  - macOS gets no `kakel://` handler.
- Reviews of the whole, fixes, merge.

## Where the built thing differs from the plan

- **The version string** is `SSH-2.0-kakel_1`, with an underscore: SSH
  allows no minus sign there. The number is `guest.Protocol`. A
  mismatch is a `*guest.VersionError`, found by `errors.Is(err,
  guest.ErrOtherVersion)`, and the host tells a guest why with the end
  reason `ReasonOtherVersion`. The page says "The host runs an older
  kakel" or "The host runs a newer kakel", and who should update; Open
  in Browser shows only in kakel's window.
- **The launcher and palette line** is "Join Shared Window", with "on
  <relay host>" as its note.
- **Files** first had no Download in kakel's window (#208). gunim's
  filemanager then got `Options.Sandboxed`, which guestview sets for
  every guest Files pane: Download and Upload go through the system's
  dialogs, files open only in the window's viewer, and nothing hands a
  file to this computer's programs (no Open with, Show in folder, New
  window or drag out). On Windows a download gets the Mark of the Web,
  as gunim saves it untrusted.
- **Wake** is nil: kakel has no resume or network-back signal on
  desktop.
- **On Linux** the scheme is a hidden desktop file of its own for each
  scheme (`NoDisplay=true`, `MimeType=x-scheme-handler/kakel;`), not a
  line in kakel's main desktop file.
- **The command line.** A start for a link is `-join` followed by a
  `kakel:` link, read through gunim's `SchemeLink` alone, never as
  options. A split or injected link is refused whole, logs one line
  with none of the arguments, and exits with code 2.
  `app.StartedForLink` and `app.ReadCommandLine` are the one way in, at
  a start and in a hand-over. `-join` typed by hand with anything else
  is an ordinary option.
- **Kept keys** are named by relay host and share ID, so the same share
  ID behind another relay never comes back in with a kept key.
- **The guest page's button** hands the link to kakel in a hidden
  frame, not by navigating the page: Firefox may put its error page in
  place of the whole page when nothing opens the link. The relay's page
  policy has `frame-src 'self' kakel:` for this, and picard's relay
  needs updating by hand. The button shows only on desktop Windows or
  Linux with a mouse.
- **The page's states** are Opened in kakel (the page went out of
  sight or was left), Sent to kakel (it lost focus and got it back),
  and kakel may not be installed (nothing in 2 s), with Download kakel.
  Each has **Join Here**, not "Join here instead".
- **kakel's own join page** says "Shared through <relay host>", as the
  window has no address bar. For a link from outside kakel the name
  field takes keys only once clicked, so a stray Enter joins nobody.
- **The end-to-end test** is `TestAKakelLinkJoinsAndTypesFromEndToEnd`
  in `app/kakellink_test.go`: the share link made a kakel link, read as
  a command line, handed to the kakel running, joined, let in, the
  host's text seen and the guest's typing received.

## How the work is done

Opus 5.5 at medium effort for every agent, reviewers too. Every test,
build and Chrome run in its own capped scope:
`systemd-run --user --scope -q -p MemoryMax=6G -p MemorySwapMax=0 …`.
Xvfb on a private display only, started and stopped by its own PID;
never `DISPLAY=:10`, never `pkill`/`killall` by name or user. CI's gate
before each push: `gofmt -l .`, `GOWORK=off ~/go/bin/golangci-lint run
./...`, `GOWORK=off go test ./...`, with no pipe between a check and the
`&&` after it.
