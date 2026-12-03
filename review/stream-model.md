# One model for a pane's stream (#220)

**Chosen: the raw byte stream, paced by what the client says it took,
with the screen sent in place of output that has waited too long.**
Every client of `serve` gets it: native kakel now, and the web client
in a browser or on a phone once #222 moves it onto `serve`, since that
is the same `serve` client code built for wasm.

It is guest's model, measured and kept, with one change: how much may
be on its way follows the line, rather than a fixed 128 KB. It beat
both what `serve` did before and guest itself in every case measured.

## The two models as they were

Neither was "whole-screen frames" against "raw bytes". Both send the
program's bytes as they come, and both send a screen in their place
when a client falls behind. They differ in what holds the sender back.

- **guest** (`guest/stream.go`): the guest says what it took
  (`took`, every 16 KB). No more than 128 KB goes out that it has not
  taken. Output that has waited over 250 ms, when there is over 64 KB
  of it, or over 1 MB of it, is thrown away, and the screen is sent in
  its place.
- **serve before** (`io.Copy` in `serve/host.go`): nothing but SSH's
  own flow control, a 2 MB window per channel. A pane's queue of 256
  chunks overflowing threw the queue away for the screen
  (`screen/watch.go`). On a slow line the 2 MB is already on the wire
  by then.

## How it was measured

`serve/streambench_test.go`, behind the build tag `streambench`:

    go test -tags streambench -run TestStreamModels -v -timeout 60m ./serve/

`STREAMBENCH=<part of a case name>` runs only matching cases. The whole
run takes about 16 minutes.

Each case is real code at both ends:

- The host is a `ui/term` terminal with a program the test plays.
- `serve` hands that terminal out through `screen.Watch`, as kakel
  does. guest hands it out through `guest.Host`.
- The client is a `ui/term` terminal on `serve.Window.Attach`, or on
  `guest.Session.Pane`.
- The line between them is `internal/slowlink`: in memory, so no root.
  It has a fixed rate each way and a fixed delay. It holds up to 4 MB
  on the way, as a relay's buffers and a phone network may.

Two profiles:

| Profile | Line | Screen | Client draws |
|---|---|---|---|
| slow line | 1 Mbit/s, 150 ms there and back | 120×40 | as fast as it comes |
| phone | 2 Mbit/s, 150 ms there and back | 50×25 | 100 KB/s |

Four models:

- **guest**: guest as it is.
- **serve before**: `serve` as on main before this change.
- **serve, old client**: this `serve` with a client of an older build,
  which says nothing of what it took.
- **serve paced**: this `serve` with this client.

"Alike after" is how long after the program stopped the client's screen
was the host's, text for text. "Bytes" is what crossed from host to
client while the workload ran.

## Numbers

Run on 2026-12-03, on the commit this file came in with. **Every figure
is from one run.** Most cases came out the same when parts were run
again. guest's log flood did not: on the slow line, a second run gave
1731 KB, alike after 7.92 s, against 918 KB and 1.46 s in the table.
Read guest's flood figures as noisy. serve paced's lead over it held in
both runs.

### Workloads

| Profile | Workload | guest | serve before | serve, old client | serve paced |
|---|---|---|---|---|---|
| slow line | idle shell, 10 keys typed | 508 B, echo 0.15 s | 428 B, echo 0.16 s | 428 B, echo 0.15 s | 428 B, echo 0.15 s |
| slow line | `ls -R` of a big tree (1.2 MB in 0.3 s) | 197 KB, alike after 1.27 s | 2581 KB, 20.58 s | 438 KB, 3.36 s | 83 KB, 0.46 s |
| slow line | vim scrolling, 60 lines/s for 10 s | 125 KB, 0.08 s | 125 KB, 0.08 s | 125 KB, 0.08 s | 125 KB, 0.00 s |
| slow line | htop, 2 redraws/s for 10 s | 70 KB, 0.00 s | 70 KB, 0.00 s | 70 KB, 0.00 s | 74 KB, 0.00 s |
| slow line | log flood for 6 s | 918 KB, 1.46 s | 3448 KB, 21.66 s | 2838 KB, 16.79 s | 772 KB, 0.29 s |
| phone | idle shell, 10 keys typed | 508 B, echo 0.15 s | 428 B, echo 0.15 s | 428 B, echo 0.15 s | 428 B, echo 0.15 s |
| phone | `ls -R` of a big tree | 134 KB, 1.32 s | 1722 KB, 6.74 s | 1143 KB, 9.28 s | 85 KB, 0.65 s |
| phone | vim scrolling | 125 KB, 0.08 s | 125 KB, 0.08 s | 125 KB, 0.08 s | 125 KB, 0.08 s |
| phone | htop | 38 KB, 0.00 s | 38 KB, 0.00 s | 38 KB, 0.00 s | 38 KB, 0.00 s |
| phone | log flood for 6 s | 742 KB, 1.06 s | 3690 KB, 21.58 s | 2916 KB, 21.65 s | 664 KB, 0.60 s |

Output that fits the line (idle, vim, htop) goes the same in all four:
byte for byte, nothing thrown away. The models only differ once the
program writes faster than the line or the client can take.

### A 10 s pause

A log runs at 60 KB/s, under both lines' rates. After 3 s the client
stops drawing for 10 s, as a phone put in a pocket does. The table says
how long after it starts again it shows the host's newest line, and how
much crossed the line in that time.

| Profile | guest | serve before | serve, old client | serve paced |
|---|---|---|---|---|
| slow line | 0.19 s, 12 KB | 0.08 s, 5 KB | 0.07 s, 5 KB | 0.19 s, 12 KB |
| phone | 1.05 s, 64 KB | 6.65 s, 435 KB | 6.67 s, 436 KB | 0.43 s, 8 KB |

What is shown meanwhile is the same everywhere: the screen as it was,
frozen. Once the client draws again it first draws what was already on
its way before the pause.

- **guest and serve paced** then jump to the screen as it is now. That
  is at most 128 KB (guest) or 32 KB here (serve paced) of old lines.
- **serve before and the old client** replay all ten seconds, line by
  line. On the slow line that replay had already crossed the line
  during the pause: SSH's 2 MB window let 600 KB of log pile up at the
  client, which a fast client reads in 0.08 s. On the phone, which
  draws at 100 KB/s, the same pile is 6.7 s of old log scrolling past.

### A late joiner

The pane is opened while the 60 KB/s log runs.

| Profile | guest | serve before | serve, old client | serve paced |
|---|---|---|---|---|
| slow line | 0.19 s, 12 KB | 0.19 s, 12 KB | 0.19 s, 12 KB | 0.19 s, 12 KB |
| phone | 0.16 s, 7 KB | 0.16 s, 7 KB | 0.16 s, 7 KB | 0.17 s, 8 KB |

In every model the joiner's first bytes are the screen as it stands,
and its first lines are the host's newest. It takes one trip there and
back and the screen's size: 12 KB for 120×40, 7 KB for 50×25.

### Typing beside a flood

One pane floods as fast as the host's terminal reads. Six keys are
typed in another pane, and each is timed until its echo shows.

| Profile | guest | serve before | serve, old client | serve paced |
|---|---|---|---|---|
| slow line | median 0.94 s, worst 1.00 s | 23.61 s, 23.72 s | 17.31 s, 17.39 s | 0.28 s, 0.29 s |
| phone | 0.15 s, 0.23 s | 2.86 s, 10.13 s | 1.19 s, 7.61 s | 0.15 s, 0.32 s |

## Why this model

- **The flood is the case that matters, and only pacing bounds it.**
  With SSH's window alone, a pane that floods puts 2 MB on the line.
  Everything else on the connection waits behind it: other panes, what
  is typed, the control channel. On a 1 Mbit/s line that is 16 to 24
  seconds. Pacing keeps only what the client can take in one trip on
  the line, so the rest waits behind a fraction of a second.
- **Raw bytes, not screens, while they keep up.** A screen of 120×40 is
  about 12 KB. A key's echo is a few bytes, and a line of vim's
  scrolling about 200. Sending screens all the time would cost far
  more on exactly the slow lines this is for. A screen is sent only to
  replace output that is already too late to be worth sending.
- **The screen, not the backlog, after a pause or a flood.** On the
  phone, catching up from a 10 s pause took 0.43 s paced, against
  6.65 s of replay. After a flood, the client was alike in under 0.7 s,
  against over 20 s.
- **Following the line beats guest's fixed 128 KB.** 128 KB is a full
  second of a 1 Mbit/s line, which is why guest's echo beside a flood
  is 0.94 s. serve paced lets on its way what the client took at its
  fastest lately, for the shortest trip there and back seen, plus
  100 ms. The floor is 32 KB and the ceiling 4 MB. On the slow line
  that is about 40 KB, and the echo came back in 0.28 s. On a fast line
  it grows, so a fast client is never held back.

## What changed in serve

- `serve/stream.go`: the pump between a session and its channel. A
  reader takes the program's output as it comes, never holding up the
  terminal. A sender sends it a piece at a time, as far as the client
  has room for. Output that is late (over 64 KB that has waited over
  250 ms) or too much (over 1 MB) is thrown away. The session is then
  asked for the screen (`CatchUp`), once there is room to send it.
  While output is thrown away like this, the reader stops reading. What
  the program writes meanwhile stays in the pane's queue, to be thrown
  away there, and the program's end is not read before the screen.
- `screen/watch.go`: `CatchUp` on a watched pane. It throws away what is
  queued and puts the screen in its place. If the program has ended,
  there is nothing left to read the screen in, so `CatchUp` hands back
  the screen the program left (`Replay`, as `Watch` sends for a pane
  that ended before it was opened). The stream sends that last.
  Without this, a program that ended mid-flood left the client on the
  first 32 KB it was sent: a failed build showed its start, never its
  error. `TestProbeSwapExits` (`serve/swap_test.go`) checks it.
- `serve/client.go`: the client says what it took (`took@kakel`, every
  8 KB). It says it as it asks for more, so a client that draws slowly
  says so late, and is sent less.
- `serve/version.go`: `Protocol` is 2. Pacing is on only when both ends
  say 2 or more.

How much the trip there and back takes is measured from when a piece
went to when the client said it took it. The shortest ever seen is
kept. A trip measured while the flood fills the line includes the wait
behind the flood, and using that grew what may be on its way at every
measure. The first flood test caught that.

## Older kakels

Nothing in an existing wire struct changed. The one new thing is a
request, `took@kakel`, with a struct of its own (`tookSaid`).

- **A new client, an older host:** the host says protocol 1 or none,
  so the client says nothing of what it took. The host sends as it
  always did.
- **An older client, a new host:** the client says protocol 1 or none,
  so the host does not pace. It still throws away late output for the
  screen, which already halves the flood numbers ("serve, old client").
  SSH's window still decides how much is on its way. The version check
  from #218 (`serve.Update`) tells the user which end to update.
- Plain `ssh` clients and the log channel are never paced.

`TestLongOutputArrivesWholeOldClientOrNew` checks that 1 MB of output
that cannot be thrown away arrives whole for both an old client and a
new one.

## What is lost: scrollback

Output thrown away never reaches the client's scrollback. The screen
sent in its place is the screen only, not the lines that scrolled off
it.

This happens when a program writes more than 64 KB faster than the
line carries it, and that output has waited 250 ms (or over 1 MB of it
waits at all). On a 1 Mbit/s line that is any big build log or `cat`
of a large file. The client then shows the right screen. Scrolling
back, though, goes from the screen straight to whatever was there
before the flood: the lines in between are missing, with no mark where
the gap is. The pane here on the host still has them all.

guest had the same gap. Sending scrollback is not part of this change.

## The flood bound

`TestAFloodHoldsUpNothingElse` (`serve/flood_test.go`) runs on every
`go test`. One pane floods a 1 Mbit/s line with 150 ms there and back.
Typing in another pane is echoed back, and the control channel carries
the host's focus to the client, each within **1 second**. The slowest
seen was 0.28–0.47 s, including under `-race`. Without pacing, the same
line holds them up by about 16 s or more (table above).
