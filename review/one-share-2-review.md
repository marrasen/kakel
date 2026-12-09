# Review of the whole feature: One share, finished

Step 10 of `review/one-share-2-plan.md` (issue #274). Reviewed on
`origin/main` at 78903d38 (9 December 2026) by an agent that wrote
none of the work. It does not close #274: the user must still run the
three scenarios on their own machines.

## Summary

**Yes, the milestone meets its goal as a person would use it.** All
three done-when scenarios work, both in the end-to-end tests and in the
real app, which I watched through screenshots. There is one kind of
share, made in one place. Its link opens in a browser and in kakel. Off
is a pause. A share of layout panes comes back on by itself after a
restart.

What is left is small. Nothing breaks a scenario:

- The plan said kakel's own `kakel.sharing.*` look tokens would not
  stay. Nine of them still do, for spacing (decision 8).
- `linkhost` was moved to `internal/oldlinkhost` for tests, not deleted.
- The browser's join page still says "Join a shared terminal window".
- Some smaller word and comment slips.
- The old link forms are still read, as planned. No issue tracks
  removing them after the next release.

Counts, over the 3 scenarios, decisions 1–8, every done-when line of
#265–#273 and the "nothing cut short" checks (59 in all): **50 done,
8 partly done, 0 not done, 1 not due yet.** A line done another way is
counted as done when it meets the goal, and named below.

I would fix findings F1 (the join page's words) and F3 (the stale
comment and labels) before closing. Each is a few lines. I would also
find the cause of #289 first, in case serve lets a guest in unasked. I
would file
F2 (the tokens), F4 (removing old link forms after the release) and
F6 (mockups) as issues. F5 (a share of Everything is called
"Everything 2") is the user's call.

## How I ran it

- `go test -count=1 -v -timeout 40m ./e2e/`, in a `systemd-run` scope
  (MemoryMax=6G), on private Xvfb displays :320 and up, with headless
  Chrome and an in-test relay. **All three pass:** `TestALinkForABrowser`
  34 s, `TestTheSameLinkInKakel` 26 s, `TestOffIsAPauseAndARestartKeepsIt`
  54 s. CI also runs them on Linux (`ok github.com/marrasen/kakel/e2e
  131.717s` on the #292 branch). Main's Checks at 78903d38 are green, and
  so is `windows.yml` on the #292 branch.
- I ran the same steps again in a test of my own, not committed. It
  takes a screenshot of each kakel window (through gunim's `Client.Shot`,
  added for this run to the e2e-only server in `app/e2e.go`, also not
  committed) and of the browser at each step. I looked at every
  screenshot. I also checked what a new guest of the first share gets
  after the restart.
- Small note: the e2e harness looks for free displays from :280
  (`e2e/harness_test.go:151`). They are private and checked for locks.
  For my runs I moved it to :320 locally.

## 1. The three scenarios, step by step

### Scenario 1: a link for a browser — works

| Step | Works? | How it was checked |
|---|---|---|
| Press + under Shares, type no name | Yes | Test and screenshot. The name field is empty, with the made-up name faint in it. |
| Tick a relay, tick One-time links | Yes | Test. A new share already has One-time links and Ask ticked, and the default relay (`settings/sharing.go:512-517`), so the ticks are no-ops when a relay is set. |
| Pick two panes from different windows, set Type | Yes | Test. `alpha` and `beta` are in two windows. |
| Press New Link: the link shows on the page | Yes | Test (read from the page's accessibility tree) and screenshot: the `http://…/s/…/#…` link shows under One-time links, with Copy and "until 00:32". |
| Open it in a browser with no kakel; Allow; both panes there and take typing | Yes | Test and screenshot: Anna is asked "Someone calling themselves Bo asks to join "alpha" and 1 more". After Allow, the browser shows alpha and beta side by side, with Bo's typing and its output in each. |
| The share is called after its panes, not "Share 1" | Yes | Test (state) and screenshot: the list row, page title and chip say `"alpha" and 1 more`. |

**Where the test differs from the scenario:**
- The browser runs on the same machine as the host, not on another
  computer. That cannot be helped in a test.
- New Link is pressed while the share is off. kakel turns it on first
  (`app/sharelinks.go:274`). The scenario does not say to turn it on, so
  this fits it.

### Scenario 2: the same link in kakel — works, with one difference

| Step | Works? | How it was checked |
|---|---|---|
| The page offers Open in kakel | Yes | Screenshot: "Join a shared terminal window", Name, Join, and **Open in kakel** under it. |
| The two panes land in Machines › Shared with you as ordinary panes | Yes, see below | Test. Bo's kakel joins and Anna allows. The card under Shared with you lists both panes. Bo types in each, and it shows in Anna's panes. |

**Where the test differs from the scenario:**
- The browser does not start kakel through the system's `kakel:` link
  handler. The test catches the link the page hands over and starts
  `kakel -join <link>` itself (`e2e/share_test.go:300-301`). The real
  handler, on Windows above all, is only covered by the user's own run.
- Only the pane the host is in opens by itself. The test opens the
  other one with a click on the card (`e2e/share_test.go:391-400`).
  Both "land" under Shared with you, but only one opens as a tab with
  no click. This is how joining has worked since #252. Whether
  "land" means "open" is the user's call (finding F7).

### Scenario 3: off is a pause, and a restart keeps it — works

| Step | Works? | How it was checked |
|---|---|---|
| Turn a share off: the guest is disconnected | Yes | Test and screenshot: Bo's card says "Sharing stopped", and the pane is "ended". |
| …and nothing on its page changes | Yes | Test: every box, choice and field on the page reads the same before and after (`samePage`). |
| Turn it on: the same code, panes and options | Yes | Test: same code, picks and options. Bo gets back in with the same code, as Connect to Another kakel with no SSH key (#296). |
| The same for the agent share | Yes | Test: Share with Agent from beta. `kakel -mcp` reads beta with the code. While off it is put out and its code is refused. On again, the same code reads beta again. |
| Save a window as a layout, share two of its panes, quit, start again with the layout: the share is on, with those two panes, untouched | Yes | Test and screenshot: after Exit and a new start, the share is on, reached through the relay, with the layout's two panes, the same settings and the same code. A new guest gets exactly those two panes. |

**Also seen, all as the plan says:**
- After the restart, the first share (alpha from no layout, beta from
  the window later saved as "work") lists alpha as not open. A new guest
  of it, Dee, got only beta's pane (`p4`). A reused pane id did not
  leak into it.
- The second share's made-up name changed across the restart, from
  `"beta" and 1 more` to `"bash 2" and 1 more`. The panes were named by
  a `printf` title, which a new shell does not repeat. Nobody had joined,
  so by decision 7 the name follows the panes. This is right by the
  plan. A user may still be surprised to see it.

**Where the test differs from the scenario:**
- The test turns on Open at start for the layout itself, before
  quitting. The scenario says "open it again with that layout", which
  fits.
- "On, with those panes" is checked through kakel's state, not the
  page. I checked the page in screenshots.

## 2. Decisions 1–8

**D1. Only shares — done.**
- The list has Shares with +, People with +, and Set up
  (`view/sharingpane.go:321`, `:342`, `:354`). Everything and each agent
  share are rows under Shares. There is no Window links or separate
  agent row.
- Share This Window… (`view/keys.go:116`) makes a share with this
  window, one-time links, Ask, the default relay and Type, turns it on,
  makes a link and opens its page (`app/sharewindow.go:167`).
- Share with Agent (`view/keys.go:111`) makes a new agent share each
  time (`app/agents.go:375`).
- The Everything share stays, and still writes the old remote-access
  fields (`settings/sharing.go:620-639`).
- **Done another way:** the plan said the start question becomes "Turn
  *share* on again?" for each share that was on. Instead, saved shares
  and agent shares come back on with no question (`app/shares.go:678`,
  `app/agents.go:561`). Only Everything still asks ("Turn on Everything
  again?", `app/serving.go:1410`, with Ask / Turn on / Stay off). This
  fits scenario 3's "without being touched" (#279, #277).

**D2. A link works for anyone — done.** Every share's New Link makes a
`relay/s/<place>/#secret` link (`app/sharelinks.go:305`). It opens the
web client, which offers Open in kakel. The old `#code/share/secret`
form is still read (`app/shares.go:1244-1249`, `app/windows.go:191`),
"for one release": not due yet (see section 4). Everything's page warns
beside New Link (`app/sharelinks.go:353`, shown at
`view/sharepage.go:982`). Codes are unchanged.

**D3. Where and who — done.** Where offers A relay, A port here and This
computer (`view/sharepage.go:130`, `:207`). Who offers An agent on this
computer, which goes with This computer (`view/sharepage.go:270`). There
can be many agent shares, each with its own code. `agentWindow.Use`
matches a code to its own share, and only while it is on
(`app/agents.go:1065`).

**D4. The web client shows what the share gives — done.** Every window
is joined into one dock tree (`guestview/flow.go:893`,
`guestlook/layout.go:106`). On a phone a switcher moves between windows
(`guestview/switcher.go`). Everything's link shows every window (#280,
`TestAnEverythingLinkOpensInABrowser`).

**D5. Off is a pause — done.** `turnShare` only sets `On`
(`app/shares.go:637`). Agent shares keep their panes, options and code
(`app/agents.go:583`). `agent.Server.HangUp` puts out only that share's
agents (`agent/server.go:294`). A code changes only on New Code
(`app/shares.go:1272`, `app/agents.go:618`). Remove Share… is the only
way to throw a share away (`settings/sharing.go:532`; Everything cannot
be removed). A link made before off is refused after on
(`TestALinkFromBeforeOffIsRefused`).

**D6. Picked panes keep a name that lasts — done.** A pane gets its
layout and slot in `intoSlot` (`app/layoutopen.go:1060`). Picks are
named again when layouts change (`app/sharepicks.go:301`), marked Gone
at start (`settings/sharing.go:553`), and found again
(`app/sharepicks.go:380`). The page says "Not open since kakel
restarted." with Remove (`view/sharepicks.go:166`), "Save this window as
a layout to keep it shared after a restart." with Save as Layout…
(`view/sharepicks.go:219-220`), and which window it took when a layout
is open twice (`view/sharepicks.go:89-106`). A share with nothing left
stays on and says so (`view/sharepicks.go:51-58`).

**D7. The name is optional — done, one rule done another way.** Names
are made up in `app/sharenames.go:320` and kept in
`settings/sharenames.go`. The rules match: Share N, Window "log",
"make test" on picard, "make test" and 2 more, Folder "Downloads",
Agent: …, … for Anna, a number for a second of the same name. A name
freezes at the first let-in (`settings/sharenames.go:196`). Clearing it
goes back to the made-up name.
- **Done another way (F5):** a saved share that gives everything is
  called **Everything 2**, not **Everything**. The Everything share
  itself always holds the name "Everything" (#290, look item 1).

**D8. The look comes from gunim — partly done (F2).** The pane is built
from gunim's SidePages, Checkbox, Segmented, Labelled, Form and Fold.
kakel's #264 helpers (`spCard`, `spBlocks`, `spOption`, `spTick`,
`spLead`) are gone. But nine `kakel.sharing.*` tokens are still defined,
all for spacing and width (`view/sharelook.go:30-47`,
`view/sharepage.go:79`), and `pickIndent` is a small node of kakel's own
(`view/sharelook.go:65`). #290 says why: gunim has no token made from
two others.

## 3. Each issue's done-when, against what was merged

**#265 Spike (PR #276) — done.** The write-up is
`review/share-links-spike.md`: door, page, fragment secret, user name,
what changes in `serve`/`guestconn`, the web client with several
windows, sizes (#266 L, #268 M). No relay change was merged.

**#266 Every share's link is /s/ (PRs #278, #280) — done.**
- Opens in a browser, and after Allow the guest has what the share
  gives: done (`TestASavedShareLinkOpensInABrowser`,
  `TestAnEverythingLinkOpensInABrowser`, scenario 1).
- Offers Open in kakel and lands in Shared with you: done
  (`TestASavedShareLinkJoinsFromKakel`, scenario 2).
- The old form is still read for one release: done
  (`TestTheOldShareLinkStillJoins`).
- Everything's warning: done (`view/sharepage.go:982`).
- No relay change: done.

**#267 Window links become shares (PR #288) — partly done.**
- Share This Window… makes a share with those choices and opens its
  page: done (`app/sharewindow.go:167`).
- `app/windowlink.go` and `linkhost/` deleted, nothing imports them:
  **partly (F8).** `app/windowlink.go` is gone. `linkhost` moved to
  `internal/oldlinkhost`, and three test files import it
  (`app/oldlink_test.go`, `webclient/guest_test.go`,
  `guestview/files_test.go`). They check that a window link from a
  v0.12.2-beta.28 host still joins. No product code imports it.
- A window link open when kakel updates keeps working: **done another
  way.** #288 reads this as "a guest can still join a window link from
  an older kakel" (`TestAnOldWindowLinkStillJoins`). A host updating
  restarts kakel, which ends its links either way.
- The Window links row is gone: done.

**#268 Every window in the web client (PR #281) — done.**
- Two windows side by side, arranged freely: done.
- A phone switcher: done. Open: #286 (it keeps moving while idle),
  #299 (an option shrinks and grows back).
- Everything shows every window, and new ones: done. Client side in
  #281 with a test host, and a real Everything in #280.
- Chrome tests at desktop and phone sizes: done
  (`webclient/windows_test.go`).

**#269 Off is a pause; many agent shares (PR #279) — done.** Every line
has its test: `TestOffIsAPauseForASavedShare`,
`TestOffIsAPauseForTheAgentShare`, `TestOnlyNewCodeChangesTheAgentCode`,
`TestRemoveShareThrowsAnAgentShareAway`,
`TestEachAgentShareHasItsOwnPanesAndCode`.

**#270 Picked panes last across restarts (PR #277) — done.** Every line
is in D6. Tests include `TestPicksLastARestartWithALayoutOpenedAtStart`
and `TestTwoAgentSharesFromShareWithAgentLastARestart`. A new rule was
added on top: a closed pick comes back when its layout opens again.

**#271 Names made up (PR #283) — partly done.**
- The rules: partly. All rules hold, except that a share of Everything
  is "Everything 2" (F5, from #290).
- Follows the settings, freezes at the first join: done.
- Clearing goes back to the made-up name: done.
- The list, overview, chips and question show it and fade: done (seen
  in screenshots; filmed in `TestShotsShareNames`).
- Tests for each rule: done (`app/sharenames_test.go`,
  `settings/sharenames_test.go`). Open: #289 (`TestAKnockDoesNotFreeze`
  is flaky; it may be a real race in serve's asking).

**#272 The Sharing pane on gunim's widgets (PR #290, gunim#647) —
partly done.**
- Shares (+), People and Set up only: done.
- Where offers a relay, a port and This computer; Who offers An agent:
  done.
- The menus make shares with choices filled in: done.
- Built from gunim's widgets, no #264 helpers or `kakel.sharing.*`
  tokens: **partly (F2).** Nine tokens and `pickIndent` remain.
- Mockups with the real widgets, checked against decisions 1–8 first:
  **partly (F6).** Real-widget stills and films are on the `shots/272`
  branch (r2–r5). But no separate set of the six mockups the plan names
  was made and checked before the work. "A pane not open since kakel
  restarted" and "the web client with two windows" are not in that set;
  they are filmed elsewhere (#277 `TestShotsSharingPicks`, #281
  `TestFilmAGuestSwitchingWindows`).
- Screenshots, still and moving, at 1400 and 480 px: done (and 1100).
- #290 left one look item for a later gunim issue: One-time links' text
  is narrower than its siblings.

**#273 Scenarios as tests, and words (PR #292) — partly done.**
- Scenario 1 in headless Chrome: done.
- Scenarios 2 and 3 with two kakels on a private Xvfb, with a restart:
  done.
- `docs/` and the help say how sharing works now: **partly (F1, F3).**
  `USAGE.md`, `FEATURES.md` and `WORDING.md` match what the app does.
  (`docs/` itself holds only pictures.) But the browser's join page and
  the help's file list still use old words.

**#293 and #294 (PRs #296, #297), found while doing #273 — done.**
Joining by code with no SSH key works (`remote/window.go:82`, seen in
scenario 3). Ticks no longer jump back (`view/heldedits.go`). The
`k.sshKey()` step #296 said could go is gone from `e2e/`.

## 4. Nothing cut short

- `app/windowlink.go`: gone. `app/windowlinkfiles.go`: gone.
- `linkhost`: moved to `internal/oldlinkhost`, test-only (F8, partly).
- The Window links row: gone. No "Window link" words in `view/` or
  `app/`. `USAGE.md:853` mentions old window links only to say they
  still join.
- **The old link form, after its release: not due yet (F4).** The plan
  says the old `#code/share/secret` form is read "for one release, then
  goes". The last tag is v0.12.2-beta.28 (7 December), which came before
  `/s/` links. So the release that brings `/s/` links has not happened,
  and the old form must stay for now. The same holds for the old
  `gt1-<port>-<secret>` agent codes (`agent/agent.go:357`) and
  `internal/oldlinkhost`. No issue tracks removing any of them.
- TODOs: none added by this milestone. The one in
  `settings/sharing.go:638` is from milestone 4 (74feb8c7).
- Skipped tests: none added by this milestone, except the usual ones.
  e2e skips on Windows, with `-short`, or with no Xvfb or Chrome. The
  `KAKEL_SHOTS` films skip with no folder. `app/codejoin_test.go:176`
  skips on Windows (Unix socket). `settings/sharenames_test.go` skips
  when an id is not given again.
- Half-wired options: none found. Each choice on the share page changes
  what the app does, and is covered by `view/heldedits.go`.
- Words: see F1 and F3.

## 5. Findings

Each finding is marked done, partly done or not done.

**F1. The browser's join page still speaks of one window — partly
done.** `guestview/words.go:15` says "Join a shared terminal window",
and `:37` says "The window opens here when the host allows you." A share
can now be several windows, panes or Everything, and kakel's own
dialog says "Join Share" (`view/launcher.go:498`). Suggest "Join a
share" and "It opens here when the host allows you." *Fix before
closing.*

**F2. Nine `kakel.sharing.*` tokens and `pickIndent` remain — partly
done.** `view/sharelook.go:30-47`, `view/sharepage.go:79`,
`view/sharelook.go:65`. Decision 8 and #272 said what gunim lacks goes
into gunim. These are spacing measures and a page width, which gunim
has no token for. *File an issue in gunim (page width, section spacing,
an indent made from the checkbox's size and gap), or the user accepts
them.*

**F3. Stale comment and labels — partly done.**
- `app/sharenames.go:16-17` says a pane on this computer is named
  `"make test" on this computer`. The code adds "on …" only for another
  machine (`app/sharenames.go:275`).
- The help's File Locations calls the shares' host key "Remote access
  key" (`view/helpview.go:184`, and the Portable line at `:188`). So does
  Settings (`view/settingspane.go:456`). It is every share's host key
  now, and WORDING.md says Everything, not Remote access. The new
  `kakel_key` (#296) is not listed there either.

*Fix before closing: a few lines.*

**F4. No issue tracks removing the old link forms — not due yet.**
After the release that first carries `/s/` links:
- `parseShareKeyLink` (`app/shares.go:1244-1249`) and its use in
  `app/windows.go:191` go.
- The `gt1-` agent codes go (`agent/agent.go:357`).
- `internal/oldlinkhost` and its tests go, once older hosts are gone.

*File an issue now, so this is not forgotten.*

**F5. A share of Everything is "Everything 2" — partly done.**
`settings.EverythingName` is held by the Everything share
(`app/sharenames.go:46`, `:119`), so decision 7's "Everything:
**Everything**" can never happen for a saved share (#290). *The user's
call: accept, or name a saved share of everything differently.*

**F6. Mockups were not made as their own step — partly done.** See
#272 above. The work was looked at many times with the real widgets. The
plan's check, every mockup against decisions 1–8 before any issue, was
not written down. *Nothing to fix now. Accept, or note it for the next
milestone's process.*

**F7. Scenario 2 opens one pane, and lists the other — done, worth a
look.** `e2e/share_test.go:391-400`. Both panes are in Machines › Shared
with you, as ordinary panes. Only the host's current pane opens as a
tab by itself. *The user's call when running scenario 2.*

**F8. `linkhost` moved, not deleted — partly done.**
`internal/oldlinkhost` is imported only by tests (see #267). That is a
reasonable way to keep older hosts tested. *Goes with F4.*

## 6. Sharing issues that stay open

| Issue | What | Block closing? |
|---|---|---|
| #285 | Guest folder lost on a slow files channel (likely a real race in `guestview/files.go`) | No. Files in a guest page, not the scenarios. |
| #286 | Phone window switcher keeps moving while idle | No, but it breaks "animation first" and wastes frames. Fix soon. |
| #287 | A late guest does not learn a pane's folder until the next prompt | No. |
| #289 | `TestAKnockDoesNotFreeze` flaky: a second knock may be let in unasked | **Find the cause before closing.** If it is a real race in serve's asking, a guest could get in without Allow. |
| #291 | `TestANamedShareSpendsItsLinkAtJoin` flaky (hang-up reason after `Wait`) | No. Likely a test timing issue. |
| #299 | Guest switcher: an option shrinks and grows back when a window's first pane closes | No. |
| #301 | Keys typed before the first shell has the keyboard at start are dropped | No. Not sharing; it fails safe. |
| #247 | Guest page small things (Waiting → window stall, about 100 ms) | No. Milestone 4's leftover. |
| #253 | Leftovers from #252, such as a spent link share blocking a plain Connect to the same address | No, but the first item could confuse a user. |

I found no other open sharing issues. Main's CI is green at 78903d38.
