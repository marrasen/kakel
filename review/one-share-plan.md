# Plan: one share feature

Asked for on 3 December 2026. Milestone "One share", issues #216–#229. kakel has three separate ways to share,
each with its own dialog, settings and protocol: remote access (another
kakel uses this one), a window shared with a link (a browser guest), and
panes shared with an AI agent. They become one feature: **shares**, set
up in one Sharing pane, all carried by one protocol.

Each step below is one pull request: the work, a review by an agent that
did not write it, fixes, CI green on Linux and on Windows (run
`windows.yml` by hand on the branch), then merge.

The mockups in `review/one-share/` are HTML in kakel's colours and
font, not gunim drawing. Build against them, then screenshot the real
thing on a private Xvfb, moving as well as still.

## What is wrong today

- Three relay URLs are kept apart: `relay.url` (remote access),
  `shareLink.relay` (links) and `relayLast` (connecting). Each has its
  own Through choice.
- Remote access is set up in two places. Port and Listen on are in both
  Settings and the dialog; the relay only in the dialog. Keys are
  managed in both, by duplicated code.
- The agent share has four names: "Share Panes…", "Share with an
  Agent", "Agent Share" and "Share Pane with Agent". Its dialog lists
  only this window's panes, though the share covers the whole app.
- "Use with ssh…" and "Tunnels with ssh…" are one dialog.
- A guest who opens a link in kakel gets a window of its own with
  different rules: its panes cannot be split freely, moved, or handed to
  an agent.

## Decisions

- **A share is saved and named**, and has four parts:
  1. **Where** they reach it: a port of this computer, a relay, or (for
     an agent) this computer only. A share may use a port and a relay.
  2. **Who** may come in: people you know (their kakel's key), one-time
     links, a code. **Ask me each time** goes with any of them. After
     allowing someone from kakel, "Remember" adds them to People.
  3. **What** they get: Everything (today's remote access: every
     window, new shells, files, tunnels), or picked windows, panes,
     folders and tunnels. "And whatever I move into it" for a window.
  4. **What they may do**: Watch or Type, files None / Look / Change,
     new shells, tunnels. These are each item's defaults; an item can
     override them.
- **Pane size**: who sets it is part of each share and can be changed
  while it is live. By default the person joining sets it, because
  whoever shares wants them to see what is shared. With several people
  in, the last one to type.
- **Type lets the client pass a pane to their own agent.** No separate
  right: an agent can drive their computer anyway.
- **One protocol: `serve`.** The link features of `guest` move into it,
  and `guest/` goes.
- **The client side**: a share you join is a machine in the Machines
  pane, under "Shared with you", and its panes are ordinary kakel panes:
  split, moved, tabbed, saved in layouts, handed to an agent. The host's
  arrangement is offered (Arrange like Anna, Follow Anna), not imposed.
- **The web client** on a desktop arranges tabs and splits freely too.
  The phone layout stays as it is.
- **One relay list, one People list.** Every relay field elsewhere picks
  from the list.
- **The Sharing pane** is laid out like the machine pane: a list on the
  left (shares, people, set up), a page on the right. It replaces the
  Remote Access dialogs, Share Window with Link, the Agent Share
  dialog, Tunnels with ssh and Settings › Sharing. The guest's
  Allow/Refuse question stays a dialog, as does "Turn on remote access
  again?" at start.

## The protocol spike

Branch `spike/serve-scope`, commit `df0b3b2b`, not merged. It showed:

- `serve` can hold a client to one window's panes with little change:
  `serve/scope.go`, one gate for every channel (`serve/host.go`), one
  for connection-wide requests (`serve/server.go`), and the list of
  open panes filtered per client (`serve/control.go`). The gate refuses
  anything it does not name, so a feature added later is closed to
  guests until opened on purpose. Test:
  `TestAScopedClientReachesOnlyItsWindow`.
- The `serve` client builds for wasm with no change, and is about
  288 KB smaller than the `guest` client.
- **The risk** is moving `guestview` (the guest page, in a browser and
  in kakel) off `guest`'s state messages (layout, focus, whole-screen
  frames) onto `serve`, whose control channel only goes from host to
  client today.

What `guest` has that `serve` lacks, and the size of moving it:

| Feature | In serve | Size |
|---|---|---|
| Watch or Type | spike | S |
| One window's panes | spike | S |
| One-time link keys | no | M |
| Host key check in a browser | pluggable | S |
| Ask the host, allow or refuse | no | M |
| Follow, focus, shown panes | no; control channel one-way | M |
| Who sets the size | resizes to the watcher | M |
| Keep while away, come back | run token, stable ids | M |
| Shared folder, look or change | whole-machine Files | M |
| Theme and layout | no | S / M |
| Wire version check | same-build only | S–M |
| Back-pressure | SSH flow control only | M |

## Steps

Steps 1–7 are the protocol, in order. Steps 8–10 do not depend on them
and can go alongside. Until step 7, links keep running on `guest`.

1. (#216) Scoped clients in `serve`.
2. (#217) Share sign-in: link keys, one use, waiting for Allow, away and back.
3. (#218) A two-way control channel: focus, follow, shown, sizes, theme,
   layout.
4. (#219) The shared folder for scoped clients.
5. (#220) One model for a pane's stream: frames with back-pressure, or the raw
   stream.
6. (#221) The relay hands share links to `serve`.
7. (#222) `guestview` on `serve`, in the browser and in kakel; `guest/` goes.
8. (#223) Saved shares, one relay list, one People list, settings moved over.
9. (#224) gunim: the machine pane's list and pages as a widget of its own.
10. (#225) The Sharing pane.
11. (#226) The client side: shares you joined in the Machines pane.
12. (#227) The web client on a desktop arranges freely.
13. (#228) The agent as a share on this computer.
14. (#229) Words and docs.
