# How kakel words things

Every dialog, button, menu row, command title and error in kakel is
written to these rules. They are here so a new one comes out right the
first time rather than being rewritten later.

## The rules

1. **Say what it is. Never what it is not.** No "not a path", "rather
   than", "nothing else", "nothing changes", "not what the shell ran".
2. **Use the words software uses.** Lost, invalid, failed, not found,
   cancel, retry, create, remove, save, reload. A program does not "go",
   "give up", "let go", "hold", "forget", "take", "kick out" or "say
   something else".
3. **The title is the message.** The body adds only what the title
   cannot: which machine, which path, one consequence. If the title says
   it all, there is no body.
4. **Never explain the program's reasoning.** The user needs the choice,
   not why kakel has to offer it.
5. **Buttons are one verb**, from a small fixed set: `OK` `Add` `Cancel`
   `Close` `Retry` `Wait` `Save` `Create` `Delete` `Remove` `Replace`
   `Skip` `Open` `Run` `Connect` `Generate` `Show` `Type` `Turn On`
   `Turn Off` `Allow` `Refuse` `Copy` `Stop` `Join` `Leave` `Use Here`
   `Follow` `Choose`. The guest's `Follow <host>` is an agreed
   exception: it names whom it follows. So is its `Arrange like <host>`,
   which puts the host's arrangement of the panes back. So is `Open in
   Browser`, on the page that says the host runs another version of
   kakel, and so are the guest page's `Open in kakel`, and `Join Here`,
   which joins in the page after the link was handed to kakel.
   No pronouns: never `Make it`, `Close it`, `Keep them`, `Leave it`.
   And never a button that renames itself to say what the next press does: that is
   rule 9. Use a tick box.
6. **`Cancel` cancels what the dialog is about. `Close` dismisses a
   dialog and leaves things running.** The same meaning everywhere.
7. **Errors are two or three words, sentence case, no full stop:**
   `Invalid passphrase`, `Enter a command`.
8. **Placeholders are a format or the word `Optional`.** Never a
   sentence, never "what to call it".
9. **If a sentence exists to excuse a behaviour, change the behaviour.**
   Retry limits, fields that are silently ignored and buttons that rename
   themselves are bugs wearing an explanation.
10. **A warning earns its place only where the action exposes something
    or cannot be undone**, and then it is one sentence stating the
    consequence.

## Vocabulary

| Was | Is |
|---|---|
| went, goes, gone | lost, closed, stopped, not found |
| give up | cancel |
| let go of | disconnect from |
| forget / forgotten | remove |
| remember / kept | save / saved |
| make | create |
| reread | reload |
| chord | shortcut |
| picture | image |
| things | items |
| hand-over | share |
| serve a window, serving | Everything, turned on or off |
| a kakel window (another machine's) | another kakel, a kakel on \<machine\> |
| take (a menu line) | choose |
| through (a server) | jump host |
| forget (a person) | remove |
| send away, put out | disconnect |
| this machine (the computer kakel runs on) | this computer |
| Remote access (the share of this whole kakel) | Everything |
| Share Panes, Agent Share, Share with an Agent | Share with Agent |
| Only watch | Watch |
| Size for | Size set by |
| Not a port, Not a proxy | Invalid port, Invalid proxy |
| Not a relay's URL | Invalid relay URL |
| A share needs a name | Enter a name |
| Take it off the list / favourites | Remove, Remove from favourites |

"Keys" means SSH keys throughout, and the keyboard kind is "shortcuts".

A **window** is only ever a window on the screen. In what the program
shows, kakel is lower case everywhere, at the start of a sentence and in
a title too.

The computer kakel runs on is **this computer**, never "this machine":
it is the heading in the Machines pane, and a field that can reach
through it offers it by that name. A *machine* is a server or another
kakel. A machine's own page heads its folders *This machine*: there it
means the machine the page is about.

### Sharing

Every way into this kakel is a **share**, and they are all set up in
the **Sharing pane** (Share › Sharing). Its list says **Shares**,
**People** and **Set up**, and **Stop all sharing** turns everything off.

- **Everything** gives another kakel, with an allowed key, this whole
  kakel: the panes of every window, shells, files and tunnels, also with
  no window open. It is turned on and off. In the Sharing pane it is the
  share named *Everything*, from `settings.EverythingName`, and its chip
  says *Everything*. The other end is **another kakel**, or *a kakel on
  \<machine\>*, and one saved in the server list a *saved kakel*.
- A **saved share** has a name the user gives it. Its page has four
  steps: *Where they reach it*, *Who may come in*, *What they get* and
  *What they may do*. They reach it through *A relay* or on *A port
  here*. Who may come in: *People you know*, *One-time links*, *A code*,
  and *Ask me each time*. What they get: *Everything* or *Pick*. What
  they may do in terminals: *Watch* or *Type*. Then *Size set by*, *Them*
  or *Me*, and *Keep while away*.
- **Share with Agent** is a share an AI agent on this computer
  reaches: the command, the chip, the first agent share's row and the
  Pane menu line of a joined share's pane all say it, from
  `settings.AgentName`. Each agent share is named after its panes, as
  other shares are: Agent: "make test" and 1 more, or Agent before a
  pane is picked.
- A **shared window** is a saved share of one window, made with
  *Share This Window…* and ended with *Stop Sharing Window*. It is a
  share like any other, with its own row under Shares.

A **person** is a kakel known by its public key. **People** lists them.
A person is *added*, *let into* a share, let into *Everything* or not,
and *removed* with *Remove Person…*. As the host allows someone,
*Remember them for this share* adds their key to that share alone.

Somebody in a share is **disconnected**: *Disconnect* on their row, and
*Disconnect All* on Everything. A share is *turned on* and *off*, and
*removed* with *Remove Share…*.

The **relay list** is one list, under *Set up › Relays*. Every relay
field picks from it, and ends in *Add a relay…*. A relay whose URL
cannot be read is named *Unreadable relay URL* wherever a relay is
named. The star's tooltip says *Use for new shares*, and *Default for
new shares* once it is lit.

A **guest** is somebody who opened a link and joins with it, and **the
host** is who shares. The host *allows* or *refuses* a guest. A guest
*can type*, or *can only watch*, and the choice says *Type* or *Watch*.
A guest *joins*, *leaves* or *is disconnected*. A guest *follows* the
host, or is *in* a pane of its own. A share's terminals have their
*Size set by* *Them* or *Me*, and a pane *sized for* a guest's page says
so. A share gives **folders**, each with *Look* or *Change*; a pane the
guest may not see is *Not shared*.

A share joined in kakel, by its link, is a card in the Machines pane, under
**Shared with you**, named for the host: *Anna's share*. Its line says
*through \<relay host\>*. Its tags say what the guest may do: *Can
type* or *Watch only*, *Files: look* or *Files: change*, and *Size: you*
or *Size: \<host\>*. *Arrange like \<host\>* puts its panes as the
host has them, and *Close Pane* closes one here alone: *\<host\> keeps
it*. *Leave \<host\>'s Share* ends it. The launcher and the palette
join one with *Join Share*.

### Your network

Your kakels together are **your network**, named by the user, as
*Home*. Each is **a kakel of your network**, with a card under **Your
kakels**. A kakel *joins* with an **invite** and is *approved*; it is
*removed* with *Remove from network…*. The network meets at a **network
relay**, listed in the Sharing pane as *\<network name\> (your kakels
only)*, never offered for links. A machine is *shared with your
kakels* or *kept on this kakel only*, or *shown to your kakels* by the
one kakel that reaches it. A kakel saved before the network **moves to
its card**: the question is *Move these kakels into your network?*, a
line says *Move \<name\> to its card*, and its buttons are *Move
Ticked* and *Not Now*, as the share offer's *Share Ticked*. A portable
copy is called *\<computer\> (portable)*.

An **invite** is one link, `kakel://network?…`, shown also as a QR code
and as **one line** of text; each lets one kakel in. The launcher's line
for a pasted invite is *Join \<network name\>*, or *Join Network* when
the invite names none, noted *through \<relay host\>*. A spent invite
says which: *used already* or *closed by the kakel that made it*. The
network's relays are **relays** in Settings › Network, added with *Add
a relay…*; each row has *Replace certificate…* and *Remove*. A kakel's
own keys are replaced with *Replace this kakel's keys…*. A network is
**home** (*This network is home*, under *Direct at home*), and a
connection is *direct* or through the relay's name.

The keys sections are named for what they give: *Your keys on your
servers*, with *Add key* and *Write again*, and a tick *Let \<server\>
sign in with its own key* per shared machine; *Lend your keys*, with
*Off*, *Ask each time* and *Without asking*; *Carry keys to your
kakels*, with a tick *Carry \<key\> to \<kakel\>*. The lend question is
*Lend your key to \<kakel\>?*, with *Allow*, *Allow anywhere for 10
minutes* and *Refuse*. A kakel card's ⋯ menu has the tick *Forward
agent*. A port is *offered* (*Offer*, *Stop offering*) and *turned on*
on another kakel, with *Open at start*.

A **layout** is one window saved to open again: its splits, tabs and the
recipe of each pane. It is never a "saved window", nor a "workspace" or
"session". A layout is saved, opened, renamed, removed,
and opens at start; a name another layout has *replaces* it. What it
does not keep is *left out*.

## Command titles

A command title is read in a flat list in the palette, with no menu or
header around it, and it heads the notice shown when the command fails.

1. **A title is a name, in Title Case, two to four words, verb first:**
   `Close Pane`, `Reload Themes`, `Open Tunnel…`. No articles, no "this
   pane's", no commas, no clauses.
2. **A title stands alone.** `Split Right`, never bare `Right`. A menu
   row may be shorter than the title only where its header already says
   the missing word.
3. **`…` means the command asks something before it acts.** A command
   that shows something and asks nothing has none: `About kakel`,
   `File Locations`, `Typing History`.
4. **Every word a title loses goes into `commandAlso`** in
   `view/keys.go`, along with the
   ordinary synonyms and both spellings, so whoever learned the old
   wording still finds the command by typing it.

A toggle is named for the thing it shows and the tick says the rest.
"Show or hide" and "on or off" never appear in a title.

**Command IDs never change.** `edit.copy`, `pane.close` and the rest are
what a saved key binding, a menu line and the shortcuts file refer to.
Renaming one breaks whatever pointed at it. Titles are free to edit. If
an ID ever has to move, `keys.Renamed` keeps the old one working.

## Status text: a row in the Machines pane

A row says what a connection **is**, now. It is scanned in a narrow
column beside a dozen others rather than read, so it is written to be
taken in at a glance and not to be read as a sentence.

1. **A state is a short phrase, lower case, no full stop:** `connecting`,
   `taken over`, `connection lost`, `cancelled`. A sentence in a column
   is the thing read last, if at all.
2. **The row is already named, so the state does not name it again.** The
   row carries the machine's or kakel's name beside the state. `the
   kakel stopped sharing` says it twice; `stopped sharing` says it once.
3. **The label is what the row is. The note is one fact about it** — who
   it is for, where it came from, how fast it is going. Not a second
   sentence.
4. **The same thing gets the same words on every surface.** A connection
   that dropped reads `connection lost` whether it carried a pane or
   another kakel. Where a state is shown in two places it is written once.
5. **A note is shown while it is changing and then goes quiet.** It
   stands for four seconds (`noteFor` in `view/view.go`), and then comes
   off the row; the pointer on the row brings it back, and so does the
   keyboard. A note takes its room from
   the name, which is what the row is for, so it earns that room while
   it is saying something new and gives it back afterwards. A copy says
   `3 of 7` and then `4 of 7`, so its note is up the whole time it runs.
6. **Nothing lives only in a note.** A note can be dropped by a narrow
   pane and is gone four seconds after it settles, so anything that
   has to be read later belongs where it can be read later. The reason a
   connection was lost goes in the account, not on the row.

A row also carries what can be done with it, drawn as something to
press: `Watch the traffic`, `Close the tunnel`. Those are actions, not
states, and follow the button rules rather than these.

## Error headings

One shape: `Couldn't <verb> <object>`. A partial success is `<What
worked>, but <what did not>`. Two failures the user cannot act on
differently get one heading between them — the body carries the error.
A command that fails is headed by `failedTitle` in `app/app.go`:
`Couldn't open the tunnel`.

## Reach for a widget, not a sentence

These exist so a dialog does not need a paragraph explaining itself. Use
them before adding body text. They are gunim's widgets.

| Instead of | Use |
|---|---|
| A sentence saying a field is ignored here | `Disabled` on the field: drawn dim, and it takes no keys |
| A field whose answer must be one of a list, typed and then refused | `widget.Dropdown` |
| A dialog that only says something worked | a toast: `(*app).worked` |

## A word shown in two places is written once

The tick boxes an agent is told to look for live in `agent`
(`agent.BoxRestart` and the rest), because the MCP server quotes them
back. The window's other words are written where the view makes them.

**Copies drift.** The MCP server once told an agent to ask the user to
tick "Restart a closed connection" after the dialog had renamed that box.
Both halves worked; only the pair was wrong.

## Tests

The rules above are about what the program says. This one is about what
is written to check it.

**A test that restates the code tests nothing.** If a dialog declares two
buttons and a test asserts that it has those two buttons in that order,
the test holds no information the code does not. It cannot fail except
when somebody deliberately changes the declaration, and then it fails by
construction rather than because anything broke. The author of the list
writes the assertion about the list; both say the same thing twice.

Worth testing is what is *computed or chosen*, where reading the code
does not tell you the answer:

| Restates the code | Worth testing |
|---|---|
| These are the buttons, in this order | A stray Enter lands on the safe one |
| The body says this sentence | A field that cannot apply takes no keys |
| The menu has this row | The row names a command that is registered |
| The title is this string | Every line fits the width the dialog draws |
| This value was set | A wrong passphrase is asked about again |

**If you find a test that restates the code, do not correct it.** Correcting
it is the work this rule exists to avoid. Instead:

1. **Make it unnecessary.** Usually the test exists because the same
   wording is in two places and something has to check they agree. Put
   the wording in one place and the test has nothing left to catch.
2. **Delete it** once it is unnecessary, or if it always was.

A test that is merely *coupled* to wording — one that presses a button by
its title on the way to checking something real — is not restating
anything. Do not delete it.

The general form, which is not only about wording: **a test asserting
that two things agree is usually a sign they should be one thing.** The
test is a runtime check of an invariant that could be structural, and it
only checks the pairings some test happens to reach. Making the two into
one moves the check to the compiler, where it covers every use and costs
no lines. The same applies to a default written in two places, a limit, a
path, a format.

One test from this codebase was worse than useless: it asserted that a
dialog carried a sentence explaining that a field would be ignored. Rule
9 says that sentence is a bug. The test pinned the bug in place, so
fixing the field failed the build. Watch for tests that defend the things
these rules remove.

## Dialog titles

A dialog opened by a command is titled with the command's title, less
the `…`: `Connect to Another kakel`, `Agent Permissions`. Where it names its
target it may drop the verb: `Run Command on <where>`.
