# Plan: an agent on another of your kakels

Today a share with an agent is reached on this computer only: `kakel -mcp`
reads the port file in this computer's settings folder and dials
`127.0.0.1`. Somebody with a kakel network wants the panes on their desktop
(the *home*) worked in by an agent that runs on, say, a server of theirs
(the *host*).

## What the user sees

An agent share's page gets a tick for each of the network's other kakels.
Ticked, an agent on that kakel reaches the share with the share's code, as
one on this computer does. Each row says how it stands: connecting,
ready, an agent is working there, or why it can't be reached. Copy Prompt
and Set Up… on the row are written for that kakel: its own path to
`kakel`. No kakel is ticked to begin with. This computer always works.

On the host nothing is set up but the MCP server, once, with the same
line as ever: `kakel -mcp`. It needs a kakel running there, in a window or
as `kakel -serve`, run by the user the agent runs as.

## How

    agent — kakel -mcp — 127.0.0.1 — host kakel ══ serve (SSH) ══ home kakel
                                      (proxy)                    (decides)

1. **The home dials.** While a share is on with the host ticked, the home
   keeps a connection to it, signed in with its device key and pinned to
   the host's network host key (`portLink`), direct or through the relay.
   The host needs Everything on, as for Ports; a server kakel has it on.
   The other way round can't work in general: a server kakel is let in
   to a laptop only to borrow keys. For the same reason a server kakel
   can't be a home: it shows no ticks, and says why.
   The connection signs in as the user `kakel-agents`, which the host lets
   do nothing but offer: no shell, no port, no file. So the host can log
   it coming and going, and not say so in a notice each time.
2. **It offers.** A request, `agent-shares@kakel`, gives the host a list of
   tags, replacing the last: for each share, the SHA-256 of a fixed prefix,
   the host's device ID and the code. A code is 160 random bits, so a tag
   gives nothing away, and the device ID keeps a host from offering the tag
   on to another kakel to be sent the code there. The
   host answers with its path to kakel and its OS, for the prompt. The
   offer ends with the connection.
3. **The host listens** as it does for shares of its own, on `127.0.0.1`
   with its port file and a proof key, while it has a share on, and from
   the first offer until it leaves the network or ends. It goes on after an
   offer is lost, so an agent is told the home is disconnected, over a
   connection that stands, and the same code works again as the home comes
   back. `kakel -mcp` doesn't change.
4. **The host passes on.** A `use` whose code is none of its own shares'
   is matched by tag against the offers. It opens a channel,
   `agent-share@kakel`, back to the home that offered it, says hello and
   `use` over it, and gives the share an id of its own (from 2^40, clear of
   the ids of shares here). From then on a request for a pane of that share
   goes over the channel with the pane's name changed, and the answer comes
   back with it changed again. One channel for each agent and share.
   `wait` runs on the home, so it is one round trip. The home has 6 s to
   answer, less than `kakel -mcp` gives the host: a home that sleeps costs
   the agent that share, never the panes it has on the host.
5. **The home decides.** It serves each channel with its own
   `agent.Server`, through a window that knows the device. Every request
   checks that the share is on and still has that device ticked, in the
   same turn of the program as what it does; not only `use`, and again as a
   pane it asked for has opened. An untick ends the asks for a password that
   host's agents left. Read only, the other boxes, Typing History, the cap on panes
   opened and password asks work as for a local agent.

### agent

- `ErrNoShare`: what `Window.Use` says for a code it doesn't know, and the
  only error that has a server look further.
- `Config.Far func(code string) (*Client, error)`: a connection to the kakel
  that offers code's share, nil for none.
- `Server.Take(conn, window, from)`: serves one connection as one accepted,
  for `from`. The cap of 8 connections is for this computer; each `from` has
  its own, of 32 (8 agents, some with several shares), so a host can't use up
  the places here.
- `HangUpFrom(share, from)`: puts out the agents of one host, for an untick.
- `NewClient(conn)`: hello over a connection already made. No proof: SSH has
  shown who is there.
- A connection that ends closes its channels. So does `Close`, even while a
  `wait` is being passed on.
- `OnUse` and `OnGone` say `from`, so the page can say where an agent works.
  `OnGone` may be called on the program's goroutine, for many agents at
  once, so the app never waits for room in its own queue there.
- Panes of several homes are asked for at once, and one that doesn't answer
  keeps nothing from the list.
- The host reads and writes each request again, so a field only the two ends
  know is lost. Nothing may depend on one.
- The host sees the same end whether the share is off, the tick or the code
  is gone, or the line is down, so it says: use the same code again in a
  moment, and if that fails ask the user.

### serve

- `Window.OfferAgentShares(tags, take)`, `Server.OpenAgentShare(ctx, tag)`
  and `Config.AgentShares(c, n) (AgentPlace, error)`. Serve keeps the offers,
  under its lock and only for a client still connected. A kakel that
  connects again takes the place of its older connection. The request is taken
  from a client let in to the whole kakel, never a share's guest, a scoped
  client or a borrower. At most 64 tags of 64 hex digits.
- The home refuses a channel when it offers nothing.
- An SSH channel has no deadlines, and `agent` counts on them, so both ends
  run it through a `net.Pipe`.
- An older host refuses the request with nothing said: "too old".

### app

- `settings.Share.Kakels []string`, device IDs. An older kakel turns the
  whole file away for an unknown field inside a share, so it is kept in a
  table of its own, `shareKakels`, with the share's stamp, as
  `shareForWindow` is. A stamp that doesn't match drops the ticks: this
  errs to fewer ways in.
  They are marked with the share's code too: an older kakel may give the
  ID of a share it removed to a new one the stamp can't tell from it.
- `app/agentoffer.go`: the wanted offers are worked out afresh on each change (a
  share on or off, a new code, a tick, the roster, a network left) and
  compared with those running. One goroutine for each host: connect,
  offer, wait for a change or the end, try again after 2 s doubling to a
  minute, and at once as the host comes online. It pings every 30 s and as
  the computer wakes, and closes a connection with no answer.
- `Kakels` is emptied as a share changes to people or to an agent, and as
  Share with Agent takes an unused share again: a new share has no ticks.
- The host checks, as Ports does, that the client is a kakel of the roster
  as it is now: as it offers, and before each code is sent to it. A key let
  in by hand too outlives the roster.
- A kakel taken off the roster: its connection here is closed and its tick
  no longer counts. On the host, serve hangs up on it already.
- Closing kakel asks first while an agent share is on, as now. A host is
  not asked because of an offer.

### agenthost

- `Place{Name, Exe, OS}`: where the agent runs. The setup line is quoted for
  that OS, and the prompt says which machine it is for and that the panes
  are on the user's computer. The path a host gives has to be absolute, and
  is refused when it is long, has control characters, or on Windows has any
  of `"%$` or a backtick; the bare `kakel` is used then. Set Up…'s dialog
  takes the same `Place`.

## What it trusts

- The host sees the code as the agent gives it, and what passes on the
  panes. It could act as the agent does, within what the share allows, for
  as long as the tick stands; New Code ends that for a host unticked.
- Any program of that user on the host could, with the code, do the same.
  As on this computer.
- The relay sees neither: the SSH connection runs end to end.
- An offer gives a home nothing on the host: it makes the host listen on
  `127.0.0.1`, and only a code whose tag the home offered is sent to it.

## Not in this plan

- A host with no kakel running, and hosts outside the network.
- A server kakel as the home.
- The host showing the agents that work through it.

## Tests

- `agent`: a server with a far server behind it, over `net.Pipe`: use, list
  with local and far panes together, read, send, wait, open, the same code
  twice, the far end gone and back, `Close` during a far wait, caps for
  each `from`, `HangUpFrom`, names in errors.
- `serve`: offer, open by tag, replace, gone with the connection, refused to
  a guest and a borrower, an older host.
- `settings`: round trip, an older file, a stamp that doesn't match.
- `app`: two kakels on a test relay: tick, use through the host's port file,
  untick, new code, off and on, the host restarted, taken off the roster.
- `view`: the rows on every frame, and screenshots.
- `e2e`: a `kakel -serve` host and a home with a window, with `kakel -mcp`.

## Pull requests

1. This plan, `agent`, `serve`, and what `app` needs to go on as it was.
2. `settings`, `agenthost` and `app`.
3. `view`, the docs and the e2e test.

## Reviewed

An agent of its own reviewed this plan before `serve` and `app` were
written. It found a freeze (many agents put out on the program's goroutine),
a home asleep costing the agent its panes on the host, the listener and the
port file going with each lost line, dead connections nobody noticed, a
notice for each reconnect, ticks kept by a share used again, and work in
progress outliving an untick. The plan above has the fixes.
