# One share, finished

Asked for on 7 December 2026. This finishes what milestone 4, "One
share" (#216–#229, plan in `one-share-plan.md`), set out to do and did
not: one kind of share, made in one place, with a link that works for
anyone, in a web browser or in kakel.

Each step below is one pull request: the work, a review by an agent
that did not write it, fixes, CI green on Linux and on Windows (run
`windows.yml` by hand on the branch), then merge.

## Done when

The milestone is done when all three of these work on the user's own
machines, as they would do them, and not only in tests. Each is also a
test (step 9).

1. **A link for a browser.** In the Sharing pane, press + under Shares.
   Do not type a name. Tick a relay, tick One-time links, pick two
   panes from different windows, set them to Type. Press New Link: the
   link shows on the page. Open it in a browser on another computer
   with no kakel: after Allow, both panes are there and take typing.
   The share is called after its panes, not "Share 1".
2. **The same link in kakel.** Do the same, and open the link on a
   computer with kakel: the page offers Open in kakel, and the two
   panes land in Machines › Shared with you as ordinary panes.
3. **Off is a pause, and a restart keeps it.** Turn a share off: the
   guest is disconnected, and nothing on its page changes. Turn it on:
   the same code, panes and options are back. Do the same for the
   agent share. Then save a window as a layout, share two of its panes,
   quit kakel and open it again with that layout: the share is on, with
   those two panes, without being touched.

Before saying the milestone is done, step 10's review of the whole
feature must find nothing left, and the user runs all three by hand.

## What went wrong last time

- The plan's decisions said one kind of share replaces Share Window
  with Link, but its mockups (`one-share/1-overview.png`,
  `3-newlink.png`) still drew a separate one-window "Web browser"
  feature. The work followed the pictures.
- No issue said "a share's one-time link opens in a browser". #225 said
  only that New Link makes a link and copies it.
- #222 said most of `app/windowlink.go` would go; it was rewritten on
  `linkhost` instead, and Window links lived on as their own feature.
- Done was checked against each issue's list, never against the goal.

So this time every mockup is checked against the decisions before any
issue is filed, and the milestone has its own done-when (above).

## Where things stand

- **One protocol.** Everything runs on `serve`. A window link is
  already a `serve` share underneath: `linkhost` makes one per link.
- **The client side is one.** A window link, a share link or a code
  opened in kakel lands in Machines › Shared with you, as ordinary
  panes (#226, #252).
- **Two kinds of link.** A window link is `relay/s/<id>/`: the relay
  serves the web page, which opens in a browser and offers Open in
  kakel. A share's one-time link is the relay's address with
  `#code/share/secret` after it: only kakel's Connect to Another kakel
  reads it, and a browser gets a 404.
- **Four kinds of thing in the list**: shares, Remote access (the
  Everything share), Window links and Share with Agent, each with its
  own rules.
- **Off is not the same everywhere.** Remote access keeps everything.
  The agent share forgets its panes and their options and gets a new
  code (`stopSharing` and `openAgentShare` in `app/agents.go`). A
  window link cannot be off: Stop throws it away.
- **Picked panes do not survive a restart.** A share keeps a pane's id,
  and ids are given again from `p1` each start. A share that lost its
  picks is turned off at start.

## Decisions

1. **Only shares.** The list has Shares (with +), People and Set up.
   Remote access, the agent share and window links are shares like any
   other, made the same way. Menu items are shortcuts that make a share
   with its choices filled in:
   - **Share this window…**: this window, one-time links, Ask me each
     time, through the default relay.
   - **Share with Agent…**: a new agent share: this computer, an
     agent, the panes picked. Each press makes another one.
   - The Everything share stays, made from today's remote access, and
     keeps writing the old remote-access fields for older builds, as
     now. "Turn remote access on again?" at start becomes "Turn
     *share* on again?" for whichever shares were on.
2. **A link works for anyone.** Every share's one-time link is a
   `relay/s/…` link. In a browser it opens the web client; with kakel
   on the computer the page offers Open in kakel. The old
   `#code/share/secret` form is still read by Connect to Another kakel
   for one release, then goes. Codes stay as they are: typed into
   Connect to Another kakel.
   - The Everything share may make links too (decided 7 December). Its
     page warns, beside New Link: "This link lets whoever opens it use
     this whole computer as you." A link works once, within 15 minutes,
     so it gives no more than the code already does.
3. **Where** has three choices: a relay, a port here, and **this
   computer** (for an agent, through `kakel -mcp`; nobody on the
   network can reach it). **Who** gains **an agent on this computer**,
   which goes only with This computer. There can be as many agent
   shares as the user likes, each with its own panes and its own code:
   the agent names its share by the code it is given, as it does now
   (`agentWindow.Use`), so each share's code must reach only that
   share's panes.
4. **The web client shows what the share gives**, not one window. A
   share of several windows, or Everything, shows each window as its
   own set of tabs, with a window switcher on a phone. (Needs a look in
   step 1: what the web client does with more than one window today.)
5. **Off is a pause, for every share.** Off lets nobody new in and puts
   out whoever is in. It keeps the name, where, who, what and what they
   may do, the code, the port, the people, and each pane's options. On
   again brings back exactly that. A code changes only on New Code.
   Remove Share… is the only way to throw a share away. A one-time link
   that was used, or ran out, stays spent: New Link makes another.
6. **Picked panes keep a name that lasts.** A pane opened from a layout
   keeps its layout's id and its slot name (`LayoutNode.ID`) for as
   long as it lives; a window opened from a layout keeps the layout's
   id. A share keeps that name beside the pane's id. At start, when the
   layout opens, the share finds its panes by it and comes back on as
   it was.
   - A pane from no layout cannot be found again. After a restart the
     share page lists it as "Not open since kakel restarted", with
     Remove. A share with nothing left in it stays on and says so; it
     is not turned off.
   - Picking a pane from no layout says "Save this window as a layout to
     keep it shared after a restart", with a button that does it.
   - A layout open twice: the share takes the first window, and says
     so.
7. **The name is optional.** + makes the share at once and opens its
   page; the name field is empty, with the name made up for it as the
   placeholder. The made-up name follows the settings until a name is
   typed, and is frozen from the first time anyone joins (decided 7
   December), so a guest's name for it does not change under them. Clearing the field goes back
   to the made-up name.
   - Nothing picked yet: **Share 4** (the next free number).
   - Everything: **Everything**.
   - One window: **Window "log"**. One pane: **"make test" on picard**.
     Several: **"make test" and 2 more**. Only folders: **Folder
     "Downloads"**.
   - The agent share: **Agent: "make test" and 1 more**.
   - One known person and no other way in: **"make test" for Anna**.
   - The same name twice: the second gets a number, **Everything 2**.
8. **The look comes from gunim.** The pane is built from the widgets
   gunim gets in gunim#543 (settings cards, rows, NavList, the new
   Checkbox, Segmented, Menu and Tooltip), not from kakel's own
   helpers. The helpers kakel PR #264 adds (`spCard`, `spBlocks`,
   `spOption`, `spTick`, `spLead` and the `kakel.sharing.*` tokens) are
   not merged as they are: what gunim lacks for this pane goes into
   gunim instead. gunim#542's ideas (ink that reads on any accent,
   `Labelled.Fill`, legible disabled controls) go to the gunim#543 work
   rather than merging on their own.

## Mockups

Made after gunim#543's widget steps land, with the real widgets, on a
private Xvfb, not in HTML. One picture per page: the overview, a new
share before any choice, a share for a browser, the agent share, a
share with a pane "Not open since kakel restarted", and the web client
with a share of two windows. Each is checked against decisions 1–8
before the issues are filed.

## Steps

1. **Spike: share links on the relay's web page.** Measure how a share
   on the main `serve` can be reached at `relay/s/…` the way a
   `linkhost` link is: the relay's door, the page, the secret in the
   fragment, the share named in the SSH user name. Also what the web
   client does with a share of several windows. Write up the size of
   steps 2 and 4. No relay change merged yet.
2. **Every share's link is a `/s/` link.** New Link makes a `relay/s/…`
   link for the share; it opens in a browser and offers Open in kakel.
   Connect to Another kakel still reads the old form. The relay on
   picard is updated by the user (ask first).
3. **Window links become shares.** Share this window… makes a share;
   the Window links row, `app/windowlink.go` and `linkhost` go. A
   window link open when kakel updates keeps working until it ends.
4. **The web client shows every window of a share** (decision 4).
5. **Off is a pause** (decision 5), for the agent share above all: its
   panes, their options and its code are kept. Agent shares become
   many (decision 3): `app/agents.go` holds one open share today
   (`a.agents.open`); it holds one per agent share, each found by its
   code.
6. **Panes that last** (decision 6): layout and slot on a pane, kept in
   the share, found again at start; the "Not open since kakel
   restarted" row; "Save this window as a layout".
7. **Names made up** (decision 7).
8. **The pane on gunim's new widgets** (decisions 1 and 8): one list of
   shares, This computer and An agent as choices, the menus as
   shortcuts. Waits for gunim#543's widget steps (#554–#560). kakel's
   other panes follow the same widgets as a milestone of their own.
9. **The done-when as tests, and by hand.** The three scenarios above,
   as end-to-end tests (Chrome for the browser, two kakels on a private
   Xvfb for the rest), then by the user on their machines. Words and
   docs (`docs/`, the help) brought up to date.

10. **A review of the whole feature.** Last, after every other step
    is merged. An agent that wrote none of it (Opus, medium effort)
    reviews the milestone as a whole, not a pull request. It gets this
    plan, every issue's text and every merged pull request, and checks:
    - **The goal.** It runs the three done-when scenarios itself, on a
      private Xvfb and in headless Chrome, and says for each whether it
      works as written, step by step.
    - **Every decision.** For each of decisions 1–8, where in the code
      it is done, or that it is not.
    - **Every issue.** For each issue, each line of its done-when
      against what was merged. A line done another way, or left for
      later, is named, with the pull request that did it.
    - **Nothing cut short.** What the plan said would go is gone
      (`app/windowlink.go`, `linkhost`, the Window links row, the old
      link form after its release). No TODO, stub, test skipped or
      option left only half wired by this work. The words in the app
      and in `docs/` match what it does.

    It writes its findings in `review/one-share-2-review.md`, each with
    file and line, as done, partly done or not done. Every finding is
    fixed, or the user decides it can wait and an issue is filed for
    it. Then the user runs the three scenarios on their own machines.
    Only then is the milestone closed.

Steps 5, 6 and 7 do not depend on 1–4 and can go alongside.
