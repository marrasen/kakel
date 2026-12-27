# Using kakel

Keys, the shortcuts file, sharing panes with an agent, and where things
are kept. [FEATURES.md](FEATURES.md) says what each of these is for.

## Keys

Kakel comes with:

| Key | |
|---|---|
| `Shift+PageUp` / `Shift+PageDown` | scroll the scrollback |
| mouse wheel | scroll, or arrow keys on the alternate screen |
| drag | select; `Alt+drag` selects a rectangle |
| `Shift+drag` | select even while a program owns the mouse |
| `Ctrl+Shift+C` / `Ctrl+Shift+V` | copy and paste |
| middle click | paste |
| `Ctrl+=` / `Ctrl+-` / `Ctrl+0` | font size, from 8 to 96 pixels |
| `Ctrl+Shift+B` | open or close the Machines pane |
| `Ctrl+Shift+L` | go to the Machines pane |
| `Ctrl+Shift+N` | connect to a server |
| `Shift+Win+K` on Windows, `Ctrl+Alt+K` on Linux | the launcher, from any program |
| `Ctrl+Shift+A` | show every pane at once |
| `Ctrl+PageDown` / `Ctrl+PageUp` | the next / previous tab of the pane |
| `Ctrl+Shift+PageDown` / `Ctrl+Shift+PageUp` | move the tab right / left |
| `Ctrl+Shift+M` | fill the window with the pane, or put the others back |
| `F11` | fill the screen with the panes |

A paste of more than one line, or over 5 KB, opens in an editor first.
The editor colours the code the way the pane's shell reads it: bash
(and other POSIX shells), PowerShell or the Command Prompt. The text
stays plain while a program the shell started is running, and in a
pane opened through another kakel.
`Enter` pastes it, `Shift+Enter` starts a new line, and `Escape`
cancels. Settings › Terminal › Show before pasting turns this off.

A file manager pane showing a folder of a git repository on this
computer says the branch, how far it is ahead of or behind its
upstream, and how many files have changed, on its line along the
bottom. Where the repository's own settings name a program for git to
run, as a filter, only the branch is shown. Folders on servers show
nothing.

These are the ones you need most. "Edit Shortcuts" on the Help
menu, or `Ctrl+Shift+H`, lists every command and the keys that run it,
and changes them. The keys of the reader follow.

## Changing a shortcut

Open the Shortcuts tab in Settings, or press `Ctrl+Shift+H` or choose
Help › Edit Shortcuts to go straight to it. The groups are down the left,
with Changed among them.
Every command is listed with the keys that run it.

- Hover a row, or walk to it with the arrow keys, then press `+` or Enter
  and press the keys. Esc cancels.
- Press `×` on a shortcut to remove it, or Delete with the keyboard on it.
- `↺` puts the command back to what kakel comes with. Reset All does it
  for every command.
- Type anywhere in the pane to search by name, by keys, or by the name the
  shortcuts file uses. The tooltip on `+` shows that name.

A change applies at once, and a toast offers Undo. A key another command
has asks first, with Move Here. So does a key a program may need, such as
`Ctrl+R`, or a `Ctrl+Alt` key, which AltGr can need. A chord you would
type, such as a plain letter, is refused. Keys the system keeps, such as
`Alt+Tab`, never reach kakel. The launcher's key is on the first row, and
works from any program.

The editor keeps your changes in `keys.json`, which you can also edit by
hand. To start from every shortcut you have now, choose Settings › Files
› Shortcuts › Start the File. Edit it, then choose Read Again beside it.
If the file can't be read, the editor says why and changes nothing until
it can.

The file says what to change, not what the whole window does:

- Add a line to put a command on another chord. To move it, set the old
  chord to `"nothing"` as well, or the command runs on both.
- Delete a line and that chord goes back to what kakel comes with.
- Shortcuts added to a later kakel arrive on their own. A built-in
  chord that a later kakel moves does not, because your file still
  names the old one.

Every chord in the file runs before the pane sees it, so a chord a
program in the pane needs stops reaching it.

The file browser's own keys are not in the file.

## Every pane at once

Pane → Go To → All Panes…, or `Ctrl+Shift+A`, shows every pane of
every kakel window at once, each one live and shrunk, over the whole of
the screen the window is on. Each window shrinks from where it stands
into a card, and each of its tabs sits in the card the shape of the
window, its splits as they stand. Windows on other screens fly in from
their side. The arrows walk the panes, `Tab` goes through them in turn,
`Enter` goes to the one marked and `Escape` puts every window back as
it was. A click goes straight there: the pane grows back into its
window, which is in front, on that tab, once All Panes has gone.
`Ctrl+Shift+A` again closes it. The launcher (`Shift+Win+K`, or `Ctrl+Alt+K` on Linux) offers it
too: type "all panes" and press `Enter`. Where kakel cannot say where its
windows are, All Panes shows over the window it was asked in instead. The images are shrunk by the GPU rather than cell by
cell, and a window with nothing happening in it still skips the frames
it would have skipped anyway.

## More than one window

In All Panes, drag a pane to move it:

- onto a pane, and it joins it in a split, on the side of it you let
  go nearest; the half it would take lights up.
- onto another window's card, and it moves there as a tab. Onto its own
  window's card, it leaves its split for the tabs beside it.
- onto room no card covers, and it opens a window of its own where you
  let it go. A window's only pane stays where it is.
- over another kakel window, and it moves there; that window lights up
  while the pane is over it.

Each pane has a bar of tabs: those along the window's top stand in the
title bar, and one lower down over its pane. The tab with the keyboard
is underlined where the window shows more than one pane. A click on a
tab gives its pane the keyboard. Drag a tab to move it, without All
Panes:

- along its bar, to put it elsewhere among the tabs.
- onto another bar, in this window or another, to join those tabs.
- onto a pane: near an edge it splits the pane on that side, with that
  half lit, and in the middle it joins its tabs.
- outside every kakel window, and it opens a window of its own there.

Double-click a tab, or press `Ctrl+Shift+M`, to have its pane fill the
window; do it again, or click the button at the end of its bar, to put
the others back.

Each window has its own panes and its own pane in front. The Machines
pane lists the panes of every window. On each machine's card, they stand
under the window they are in: This window first, then Window 2 and the
others. Clicking a pane, or its window's row, brings that window to the
front.

Pane › **Rename Window…** gives the window in front a name of its own.
So do a right click, or F2, on a window's row on a machine's card. The
name shows on the cards, in All Panes and first in the window's title.
No two windows can have the same name. Clear it, and the window goes
back to the name of its layout, or to Window and a number.

The pin in the title bar, before minimize, keeps a window above other
programs' windows; View › Always on Top does the same. Questions and
notices show in the window you last worked in. A
window whose last pane moves away closes. Its close button asks before
closing the panes still in it, and the last window's asks as Exit does.

## Layouts

A layout is one window, saved to open again as it is.

- **Save.** Arrange the window, then choose File › Layouts › Save
  Layout… and give it a name. A window opened from a layout offers that
  layout's name, to save over it. A name another layout has replaces
  that layout, and the dialog says so before you press Save.
- **What is saved.** The splits and tabs, the window's place and size,
  and for each terminal, command and file manager the machine, the
  shell or profile, the folder and the command. Left out are readers,
  tunnels, and panes on a server or through another kakel removed
  from the list, and saving names them. Settings, the Jobs, the
  Layouts and the other tool panes are left out too, unsaid, as their
  own commands open them.
- **Start lines.** A terminal can hold start lines: lines kakel types
  into its shell as the layout opens it, as the keyboard would, each
  followed by Enter. One terminal might type `vite dev`, another
  `tail -f log/app.log`, one on a server `tmux attach`. Spaces at the
  end of a line are dropped, and a tab in one is typed as a space. A
  space at the start stays, so a shell set to ignore such lines keeps
  that line out of its history. The others go into it: Ctrl+C, Up and
  Enter runs one again.
  With Shell Setup on, the shell says when it is at its prompt. The
  first line is typed at the first prompt after Shell Setup's own
  lines, and each line after it at the next prompt, so a line that
  keeps running, as a dev server does, holds back the lines after it.
  Only Shell Setup's own marks count, so a prompt that marks itself
  as well is counted once. A shell that has said nothing five seconds
  after it first printed gets each line once it has been quiet for half
  a second. On a server whose login shell is not bash or zsh, such as
  fish, turn Shell Setup off for it: in the server's settings pane,
  pick Login Shell and clear "Let kakel follow the shell's folder and
  commands". Such a shell takes Shell Setup's lines as its own input.
  With it off, the start lines are typed as for a shell without Shell
  Setup. A shell that shows fewer prompts while it is set up than kakel
  expects gets the next line once it stands quiet at a prompt, with
  text before the cursor and no command started, for ten seconds, or
  three once Shell Setup's prompts are past; then it waits for the next
  prompt as before.
  Without Shell Setup, each line is typed once the shell has printed
  something and been quiet for half a second. A line still running
  then does not hold back the next, so keep to one line, or turn Shell
  Setup on.
  Nothing is typed into a question for a password, a passphrase, a
  one-time code or a host key, and what is typed to answer it cancels
  nothing. A prompt Shell Setup marked is never taken for such a
  question, whatever it reads. Ctrl+C or Ctrl+D cancels the lines left, and so does
  anything else typed or pasted into the pane before the last line is
  typed, by you, by someone watching it, or by an agent, and the shell
  ending. A server that fails at first gets its lines when Retry opens
  its shell. A terminal through another kakel, and a shell
  started again in its pane, is typed nothing into. Saving the window
  again keeps each terminal's start lines. They are saved in the
  settings file as plain text, so keep passwords out of them.
- **Giving a terminal start lines.** Press Start Lines… on the layout's
  card in File › Layouts › Manage Layouts. The card counts the start
  lines the layout's terminals type, as "4 terminals, 3 start lines";
  lines a terminal through another kakel holds are not counted.
  The dialog
  draws the window across its width: each pane is a box where it
  stands, its name, its machine when that is not this computer, and as
  many of its lines as fit. With more lines than fit, the last row
  says how many more. A terminal is filled
  like the editor; a pane that takes no lines is quieter, its icon
  dimmed. A dot on a pane's icon says it holds lines. The pointer over a
  box brightens its border. A group of tabs
  is one box with its tabs along its top. The tab in front shows its
  name, cut where the box is crowded. Each tab behind shows its name
  whole, shortest names first, as far as the room goes; the rest show
  their icons, and name themselves in a tooltip. In a box too narrow
  for every icon, the tabs behind are all dots and the tab in front
  keeps its icon and a pill of its own, so the one coloured dot reads
  as a tab holding lines. A box turns between icons and dots over a
  moment as the window is resized, never resting half way. Click a pane or a tab, or move with the
  arrow keys: Left and Right go along a box's tabs first, then on to
  the nearest box beside. Of two boxes as near, as the two panes over
  one across a T, an arrow goes back to the one it came from.
  Home and End pick the first pane and the last. A click, Enter or
  Space puts the keyboard in the pane's lines. Under the map are the
  pane's name and where it starts, as its shell, its machine and its
  folder, so no `cd` is needed, on a second line where the window is
  narrow, and an editor for its lines, one per line. An empty editor
  reads `npm run dev`. The
  editor is coloured for that shell, and marks a line written
  for another: a PowerShell command in a bash terminal is marked
  "PowerShell command. This terminal starts Bash.", and in a server's
  login shell "PowerShell command. This terminal starts the login
  shell." A pane that takes no lines shows a quiet well in place of the
  editor, saying what it is, such as "Start lines are for terminals.
  This pane runs a command." Tab moves from the
  map to the editor and on to the buttons, and a tab typed in the
  editor is a space. Save keeps the lines of each terminal whose lines
  you changed, with spaces at the end and blank lines dropped, and
  leaves the others as they are; Cancel and Escape keep none of what
  was typed. A command pane, a file manager and a terminal through
  another kakel have no start lines yet; lines such a terminal
  already holds stay as they are. Where the layout was removed
  meanwhile, saved over with other splits, tabs or panes, or the same
  terminal given other lines in another window, Save says so and the
  dialog stays open. Where it was saved over with nothing changed, Save
  saves, and where a window opened before that save is still open, a
  notice says its terminals keep the lines they have. A window
  opened from the layout, or saved as it, keeps the lines given here
  when it is saved over the layout again. Lines saved while that
  window's terminal is still starting are the ones typed into it.
  The lines reach only the windows opened from the layout as it is
  now, or saved as it. When the same layout is open in two windows and
  one is saved over it, the other window's terminals no longer follow
  the dialog: they keep the lines they have, and saving that window
  over the layout writes those. The same goes for a layout saved over
  by another kakel, and for a layout removed and a new one saved under
  its name. Undo of a removal puts the layout back as it was, and the
  dialog reaches its windows again.
- **Panes through another kakel.** These are kept by that kakel, and by
  the machine beyond it when the pane ran on one it reaches. Opening the
  layout connects to the other kakel once for all of them. A pane the
  layout opened there last time, and that is still open there, is
  watched again, with its program still running and its screen as it is.
  One closed there since, or any pane after that kakel was started
  again, opens new, as New Terminal there does. Closing a pane here, or
  the layout's window, or quitting, leaves the pane open in the other
  kakel: close it there to end it. If the layout is open twice at once,
  each copy has panes of its own there, and each comes back to its own
  the next time, for up to four copies. A pane the other kakel's user
  opened, that you worked in from here, is saved as a terminal there:
  the layout opens a new one, and leaves theirs alone.
- **Opening a new pane there.** A terminal runs the shell new
  terminals start on that machine, as that kakel picks it. On the
  kakel's own machine it starts in the folder it was in; on a machine
  beyond it, it starts where that machine starts it. A pane whose
  program ended there is started again there. A machine renamed in that
  kakel is still found. An older kakel there opens a new pane each time,
  a terminal in its default folder, and says so. A machine beyond the
  kakel that it is not connected to fails its pane, saying why: connect
  to it from that kakel, then press Retry.
- **From a window of tools.** Save Layout in a window that holds only
  tool panes saves the window you last worked in.
- **Open.** Choose it in File › Layouts, which lists every layout, a key
  given to it beside its name. Or type its name in the palette
  (`Ctrl+Shift+K`) or the launcher, or press Open on its card in File ›
  Layouts › Manage Layouts. It always opens in a new window, so nothing
  running is closed. Each pane starts afresh.
- **When a server fails.** Each server, and each other kakel, is
  connected to once for all its panes. One that cannot be reached
  fails only its own panes, which say why and offer Retry. One removed
  from the list since fails its panes the same way.
- **Open at start.** Turn on Open at start on a layout's card, and it
  opens in its own window each time kakel starts.
- **Manage.** File › Layouts › Manage Layouts lists the layouts as
  cards: Open, Rename, Start Lines…, Remove (with Undo on the notice)
  and Open at start.
- **A key for a layout.** Settings › Shortcuts lists each layout under
  Layouts, as Open and its name; give it a key there. Its command is
  `layout.open.<id>`, which a rename leaves as it was. A layout
  removed keeps its key, listed as Open Removed Layout, so Undo brings
  both back.

## Sharing

kakel can let others into what it has open. Each way in is a
**share**:

- **Everything** lets your own kakel on another computer use this whole
  kakel as you.
- **A saved share** is one you set up: who may come in, how, and what
  they reach. Another kakel joins it, or a web browser by a one-time
  link.
- **A shared window** is a saved share of one window, made with Share
  This Window…, which somebody with only a web browser can work in with
  you.
- **Share with Agent** lets an AI agent use the panes you pick: one on
  this computer, or on another kakel of your network that you tick.
  There can be as many agent shares as you like.

All of them are set up in one place, the Sharing pane. Everything,
saved shares and shared windows all run on one protocol: kakel speaks SSH
to the other end, on a port or through a relay (see Relays below), and
lets in only what the share gives. Share with Agent is reached on this
computer, and on the kakels of your network you tick for it.

### The Sharing pane

Choose Share → Sharing. Share with Agent, Share This Window…,
Permissions, Everything and Tunnels with ssh open this pane on their
own page, and so does every sharing chip on the menu bar.

The list on the left has:

- **Sharing**, the overview at the top. It says each way in, in one
  sentence, with whether it is on and who is in.
- **Shares**, with a plus to add one. Everything comes first. Each
  other share is a saved one, with its own name. The people in a share
  now are listed under it, and the × on their row disconnects them.
  Each agent share is a row here too.
- **People**, with a plus to add one: the kakels you know, by their
  key.
- **Set up**: Relays, and Tunnels with ssh.
- **Stop all sharing**, at the foot while anything is shared. It turns
  off Everything, every share and Share with Agent.

A switch or a choice on a page is saved at once. A typed field, such as
a name or a port, has its own Save, which shows once you change it.

Each share's badge says how it is, in one colour for each state, the
same everywhere: Off (grey), On (green), On · 1 in (blue) when someone
is in, and 1 waits (amber) only while someone waits for you to let them
in.

Ticking This computer, or An agent on this computer, makes a share an
agent's. Its terminal panes go to the agent, read only to begin with,
and the panes it picked from a layout that is not open now stay picked
for the agent. Anything an agent cannot take, such as windows, folders
or a Files pane, is let go; kakel names each one and asks first, and
asks too when the share is on or has a code. Cancel leaves the share
as it was.

### Everything

Everything is the share of this whole kakel. It lets a kakel on another computer, with a key you allow,
use this whole kakel as you: the panes of every window, new shells,
files and tunnels. It stays on with no window open, until you turn it
off. Nothing listens until you turn it on.

Choose Share → Everything, or Everything in the Sharing pane. Its page
has four steps:

1. **How they reach this kakel.** On a port of this computer: the port,
   and Reached from Here only or Any network. Or through a relay
   from the relay list, for when the other computer cannot reach this
   one. Or both. Turn Everything off to change these. Through, the saved
   server that reaches the relay, shows only once a server is saved.
2. **What they type at the other end**, for the relay: a code such as
   `7KQ2-M9XD`. kakel keeps it in `relay_code` beside the remote access
   key, so it is the same each time Everything is turned on, and
   each computer has its own. Copy Link puts the relay's URL and the
   code on the clipboard, to paste at the other end in one go. New Code
   makes another, and the old one lets nobody else in.
3. **Who may come in**: the keys let into Everything. Add Key… takes a
   public key pasted, or one of this computer's, and adds it to People,
   let into Everything. The bin beside a key takes it out of
   Everything, and disconnects the kakel it let in. Only these keys get
   in, through the port or the relay alike.
4. **How they know it is this kakel**: the host key's fingerprint, to
   check against what the other kakel shows the first time. It shows
   while Everything is on.

Then who is connected now, with Disconnect All, and Options: whether to
turn Everything on again when kakel starts (Ask, Turn on or Stay
off), and Tunnels may connect servers (see Tunnels with plain ssh
below).

The keys allowed in are kept in an `authorized_keys` file in kakel's
own directory, not the one in `~/.ssh`. If you made that file a link to
`~/.ssh/authorized_keys`, the keys added here may log in over ssh too.

While Everything is on, an Everything chip on the menu bar says so,
with how many kakels are in: "Everything · 1 in".

### A saved share

A saved share lets people into what you pick, and nothing else. Add one
with the plus beside Shares: it is made at once, and its page opens. It
starts off, through the default relay, for one-time links, asking you
each time, to watch.

A name is optional. Left empty, kakel names the share after what it
gives, such as "alpha" and 1 more, Window "log", or Share 4 before
anything is picked. The made-up name follows the titles of what it gives
until someone first joins; from then on it stays as it was. A name you
type is kept as typed, and clearing it goes back to the made-up one.

The switch at the top of the page turns the share on or off. Off is a
pause: it disconnects whoever is in, and the share's links and code let
nobody in. What it gives, who may come in, what they may do, its code
and the place on the relay its links open at all stay. On again, the
same code works, and the share is as it was.

A share's page has four steps:

1. **Where they reach it**: a relay, a port of this computer, or both.
2. **Who may come in**: people you know, by their kakel's key; anyone
   with a one-time link; anyone with the share's code. Ask me each time
   makes kakel ask before anyone gets in, known people too.
3. **What they get**: Everything (every window, new shells, files and
   tunnels, as you), or Pick: the windows and panes you tick. A window
   ticked gives the whole window, and whatever you move into it.
4. **What they may do**: Watch or Type in the terminals. Type also lets
   them hand a pane to their own agent. With Everything they may do all
   of it.

Windows and panes picked from a layout stay picked after kakel
restarts. When the layout opens, the share has them again, on or off as
it was. A pane from no layout can't be found again: its page lists it
as not open, with Remove, and offers to save its window as a layout. A
picked pane that closes is listed the same way, and comes back if its
layout opens it again. Removing the layout, or saving another window
over it, ends that: what was picked from it can then only be removed.
With a layout open in two windows, the share has the window that opened
first. A pane picked in the second window comes back in the first one
after a restart.

Then **Size set by**: Them, the default, or Me. With several people in,
the last one to type sets it. Then **Keep while away**: how long a
place is kept for someone whose connection drops: 30 minutes, 8 hours
or Until I stop. Then who is in now.

A share's port lets in that share's people, links and returning guests,
and nobody else: another share's people, and keys let into Everything,
are turned away there. Narrowing how a share is reached disconnects
whoever came in that way: unticking the port, listening on this
computer only where it was all networks, or unticking the relay. One of
the share's people can come back by a way still open.

**Disconnect**, beside someone in a share, disconnects them. One of the
share's people can come back while they are still among its people.
Take them out of the share's people to keep them out, which also
disconnects them at once. Someone who came by a link or the code cannot
come back by the same link or code.

**New Link** makes a one-time link for this share, shows it on the page
and copies it. It needs One-time links and a relay ticked; until then
the button is greyed out. On a share that is off, it turns the share on
first, and the switch at the top goes on. The link is made once the
relay has the share: until then a bar under the button says it is on
its way. If the relay has not answered within 15 seconds, kakel gives
up and says so: "Couldn't make a link. The relay hasn't answered." The
link lets one person in, once, within 15 minutes. It opens in a web
browser, or, where kakel is installed, in kakel: the page it opens has
Open in kakel. A guest in a browser types their name, waits for you to
let them in, and works in the panes the share gives, as you allowed. A
share's code is its own: New Code makes another, and the old one lets
nobody else in.

When someone comes in to a share that asks, kakel asks you, with Allow
and Refuse. Tick "Remember them for this share" to add their key to that
share's people. That lets them into that share only. It never lets
them into Everything.

A share on as kakel closes is on again as kakel starts, with the same
code and the same place on its relay, and one off stays off. The
windows and panes it gave from a layout open at start come back to it
(see above).

Remove Share…, at the foot of its page, disconnects everyone in it and
stops its links and code working.

### Joining a share

You join another kakel's Everything, or a share of theirs, from
Share → Connect to Another kakel…. The dialog says Connect: Directly or
Through a relay.

- **Directly**: type the other kakel's address, `host` or
  `host:2222`, and the key file to offer. Empty, the usual keys in
  `~/.ssh` are offered. Your key must be one they allow.
- **Through a relay**: pick the relay from the list, or paste its URL,
  and type the code. Pasting a copied link into either field fills in
  both. The relay used last is offered again. A code lets in any key.
  With no key file named, your keys in `~/.ssh` and in the SSH agent
  are offered first. kakel uses a key of its own only when you have
  none there, so a computer with no SSH key joins too. kakel makes
  that key the first time and keeps it in its own private folder as
  `kakel_key`, never in `~/.ssh`. A computer that uses it offers the
  same key each time, so "Remember them for this share" keeps working.
- **A one-time link**: choose Directly and paste it into Address. It
  lets you in once.

Each has a Through choice, as a relay on the list does (see Relays).

Connecting opens no new shell over there.

- **Everything**, reached with your own key, opens that kakel's tabs
  here, in its order: the shells already open there. Only a kakel with
  no shell open gets a new one. The first time, it is saved in Machines
  as another kakel, by its relay and code or its address. It lands in
  the Machines pane under Connected, as a machine with that kakel's
  name. The plus on its heading opens a pane on it. The servers that
  kakel is connected to get headings of their own, and their plus opens
  things on them through it.
- **A saved share**, reached by its code, a one-time link, or your key
  as one of its people, lands under **Shared with you**. It gets the
  same card a shared window gets (see As the guest, in kakel below): its
  tags say whether you can type and who sets the size, the host's panes
  are listed under it, its switch leaves the share, and its menu has
  Arrange like and Follow. The pane the host is in opens as you are let
  in. The host's panes are ordinary panes, which you can split, tab,
  move and save in a layout. Close Pane closes one here alone: the host
  keeps it. A share of Everything also has the Terminal and Files
  buttons a machine's card has, for new shells and the files over
  there. Once the share ends, the card says how, with Join Again and
  Remove on its menu.
  Join Again, or Reconnect after the connection was lost, comes back
  to your place in the share while the host keeps it. That works
  whichever way you came in, a one-time link too, and the panes you had
  open show again. Once the host has let your place go, a code or your
  key gets you in as at first, and a one-time link does not: ask for a
  new one. Remove after the connection was lost tells the host you left.

kakel tells them apart by what the other kakel says: a connection to
one of its shares, or to its Everything.

The host key is checked as for any kakel: the first time you are asked
to trust it, and a host key that changed is refused. Through a relay it
is checked under the code and the relay's name, so a new code is a new
kakel to trust.

A machine saved in the server list with the type kakel takes the
relay's URL as its address and the code in Code, and a Through as well.

A pane of a share you may type in can be ticked in Share with Agent
(see below), so your own agent can work in it. A pane you may only
watch cannot.

A link to a window shared for a web browser can be joined in kakel too:
see As the guest, in kakel below.

### Relays

The page starts with what a relay is: *A relay is a web server that runs
kakel -relay. Links, shares, and kakels you reach with a code all go through
one.* In a network it adds: *Your own computers and phones in your network meet
at its hub, not at a relay.* A browser can't reach a hub, so a link needs a
relay even in a network.

A relay joins two ends that cannot reach each other: both reach the
relay instead (see Running a relay). Everything, saved shares, window
links and Connect to Another kakel all pick from one list: Set up ›
Relays in the Sharing pane. A relay field elsewhere ends in Add a
relay…, which opens a field to paste a new relay's URL into.

- **Add a relay**: paste the URL that `kakel -relay` printed. The URL
  holds the relay's secret, so keep it to the people who should use it.
- **The star** makes a relay the one new shares use.
- **The bin** takes a relay off the list.
- **Through** says how a relay is reached: from this computer, or from a
  saved server, over the SSH connection to it, which kakel makes first
  when it is not connected. It is offered first when a share or a
  connection picks that relay, and each of them keeps its own.

kakel reaches a relay through the HTTP proxy that `HTTPS_PROXY` names
or, on Windows, the one set for the system. Set up › Relays › Proxy
overrides both: a URL such as `http://user:password@proxy:8080`, or
`none` to go straight there. A proxy found only through a PAC script,
or one that signs in with Windows (NTLM or Kerberos), is not supported
yet.

The page also has the command to run a relay of your own, with Copy.

### People

People are the kakels you know, each by its public key: the `.pub` file
beside their key. Add one with the plus beside People, by pasting the
key or by picking one of this computer's keys. Added from a share's
page, the person is let into that share. Added with Add Key… on
Everything, they are let into Everything. Added from People, they reach
nothing until you let them into a share.

A person's page has their name, which you can change, and their key's
fingerprint. Let them in, under Everything, lets them into Everything
or takes them out. Under
Shares that let them in, a tick for each saved share lets them into it.
Remove Person… takes their key off Everything and every share, and
disconnects anyone it let in now.

### Tunnels with plain ssh

A kakel with Everything on also takes ssh's own tunnels, with the
same keys and the same host key. There is no shell, so give `-N`:

    ssh -p 2222 -N -L 8080:intranet:80 kakel@office-pc

That makes port 8080 here reach `intranet` port 80 as the machine
connected to finds it. `-J` and `-W` work the same way. The user name
says where the tunnel goes out from: `kakel` for that machine itself,
or a machine saved there, by its name as the commands spell it
(`db-server` for "DB Server"):

    ssh -p 2222 -N -L 5432:localhost:5432 db-server@office-pc

At first a tunnel reaches what another kakel connecting reaches: the
servers connected over there already. Turn on Tunnels may connect
servers, under Options on the Everything page of the machine
connected to, and a saved server not connected is connected to on the
way, when that needs nothing asked: a key, or a secret while the
secrets are open. A question would wait on a screen nobody may be at,
so the tunnel is refused instead, saying to connect it there first.
With it on, another kakel connected over there can be gone through too.

Through a relay, ssh runs kakel to reach it:

    ssh -o ProxyCommand="kakel -relay-pipe https://relay.example.com/k/…#7KQ2-M9XD" -N -L 8080:intranet:80 kakel@office-pc

`-relay-pipe` takes `-proxy` for an HTTP proxy, or uses the system's.
Given a name in place of the link, it reaches a kakel saved in Machines
that serves through a relay, or a kakel of your network by the name it
goes by, so `~/.ssh/config` holds no secret. It looks as Machines does:
a machine saved in Machines first, a kakel of your network last. A name
two kakels of your network share is refused, and it says which they are.
A kakel of your network is reached through the network's hubs, tried
in order as kakel's own windows try them, never directly at home, and
`-proxy` counts for it too.

Plain ssh signs in with your own ssh key, not with kakel's device key,
which stays sealed inside kakel. So let your key in on that kakel
first: on its Sharing pane, **Add Key…** on Everything, with your
`~/.ssh/id_ed25519.pub` (see People above); or, on a server, start it
with `kakel -serve -allow id_ed25519.pub`. Until then ssh says
"Permission denied (publickey)". Then:

    Host desk
        User kakel
        ProxyCommand kakel -relay-pipe desk

    ssh -N -L 3773:localhost:3773 desk

The first time, ssh asks whether to trust desk's host key, as it does
for any new server.

Share → Tunnels with ssh, or Tunnels with ssh under Set up in the
Sharing pane, says all this with the commands filled in for this kakel:
its port, its name, its relay and the machines saved here, each with a
Copy beside it.

## Share with Agent

Click into a terminal and choose Share → Share with Agent. That makes a
new agent share with the terminal in it, turns it on, and opens the
Sharing pane on its page. Each press makes another one, named after
its panes, such as Agent: "make test", and on (an agent share that is
off, gives no pane and was never on is used first rather than another
made beside it), each with its own panes, its own options for
each pane and its own code. An agent given one share's code reaches
that share's panes only. The plus under Shares makes one too. It is a
share like the others, reached on this computer and on the kakels you
tick for it, and its page has three steps:

1. **Set up the agent, once.** Pick the agent the prompt is for --
   Claude Code, Codex, Cursor, or another host that takes a JSON MCP
   config -- and press **Set Up…** for the command line, or the JSON for
   a host set up by a file, that adds kakel's `kakel -mcp` server. The
   agent picked is saved with the share.
2. **Give it the code.** **Copy Prompt** puts a prompt on the clipboard
   and does nothing else. Paste the whole of it to the agent. It carries
   the code and says how that host adds the server. What the tools do
   and what the rules are come from the server's own instructions once
   the agent connects, so the prompt does not repeat them. **Copy Code**
   copies the code alone. The code stays the same off and on again,
   and when kakel starts again. It is kept in a file only you can read,
   as share codes are. **New Code** makes another: the old one lets
   nobody in after, and an agent it let in is disconnected.
3. **Pick the panes it may use.** Every window's terminals are listed,
   under the window's name. A tick puts a pane in the share, and taking
   the tick away takes it out at once. A pane of another kakel that lets
   you only watch it cannot be ticked; one you may type in can.

The switch at the top turns the share on, with a code and no pane yet
the first time. Off is a pause: it disconnects the agent and the code
lets nobody in, and the panes ticked, what each may do and the code all
stay. Ticking a pane while it is off puts the pane in and leaves it
off. On again, the same code reaches the same panes, once the agent
gives it again. A share on as kakel closes is on again as kakel
starts, with the same code, and one off stays off. Panes ticked from a
layout come back to their own share as the layout opens, each with what
it may do, whether the share is on or off; a pane from no layout is
listed as not open, with Remove (see the share's page above). Pausing
one agent share leaves every other's panes and code as they are. Only the switch
turns it off: taking the last pane out, or closing it, leaves the share
on with its code still working, reaching no pane until you tick one.
**Remove Share…** at the foot of the page is the one way to throw the
share away. While any agent share is on, even with no pane, the "Share
with Agent" chip shows on the menu bar and opens its page, and closing
kakel asks first.

Under each pane ticked, four tick boxes say what the agent may do there:
read only, read cleared scrollback, open more panes, and restart the
connection. A badge beside the pane says the same in a few words. Each
pane ticked starts Read only, with the other three off: the agent can
read it and type nothing until you untick Read only. A change takes
effect at once, for that pane alone. Switching a pane to Read only
ends a password ask the agent left on it. A pane the agent opens from
one you ticked allows what that one allows, and goes when you take that
one back: its boxes are greyed, and are set on that one. The agent
opens at most four panes under each pane you ticked, counting those it
opens from panes it opened. Ticking a pane the agent is opening makes
it yours, set as you tick it. A pane of another kakel that lets you only watch it takes nothing
from the agent: no typing, no restart, no pane opened beside it and no
password asked for on it.

An agent that hits a password prompt can ask you to type it
into the pane: a chip at the end of the cursor's line says what it
wants, what you type goes to the program, and the agent is told you
typed something and never what. The chip goes once you have typed it
and pressed Enter, or the agent stops waiting. Nothing of it is written
into the terminal, so the program's screen and what you scroll back
through are left alone. A guest on a shared window sees the chip too,
and can type the answer.

### An agent on another kakel

The agent can run on another computer of yours, such as a server, and
work in the panes you have here. Both computers have to be in your
kakel network (see "Your kakel network").

1. On the share's page, under **Your other computers**, tick the kakel the
   agent runs at. The line under it says how it stands: Connecting…,
   Connected, how many agents work there, Offline, or why the
   connection failed.
2. Press **Set Up…** under that kakel once, and run the command line on
   that computer. It is the same `kakel -mcp` server, with the path kakel
   has there.
3. Press **Copy Prompt** under that kakel, and paste it to the agent
   there.

The other computer needs a kakel running, in a window or as
`kakel -serve`, by the user the agent runs as, with Everything on. Both
kakels need a version that knows this. The panes stay here, and this
kakel decides each thing the agent asks: the ticks, what each pane
allows, password prompts and Typing History all work as for an agent on
this computer.

No kakel is ticked to begin with. Taking the tick away disconnects the
agents on that kakel at once, and the code stops working there. A kakel
removed from your network loses the share too, and one that replaced its
keys has to be ticked again. While this computer is asleep or offline
the agent is told so, and the same code works again once it is back.

The connection goes through your network's hub, which cannot read it,
also when both computers are at home: with no hub reached, the agent
waits. Programs run by your user on the other computer can use the share
if they have its code, as on this one. **New Code** gives the share
another, on every kakel.

A server kakel cannot share its own panes this way: your other computers
do not let it in.

### What the agent typed

Kakel writes down what an agent types, and Share → Typing History, or
Typing History under a pane on the page, shows it for that pane. You hand the pane over, you give the access
and you hold the secrets, so what the agent does in there is yours to
read. It is what the agent sent, not what the shell ran: a line it
edited before pressing Enter is there as it was typed. A secret you type
at the agent's asking is not in it, because you typed that yourself.
The record lives as long as the pane: it is capped, it says how many of
the oldest entries it has dropped, and it goes when the pane closes.

## Sharing a window

Somebody with a web browser, and no kakel, can work in one of your
windows with you. They see its terminals as you do, and type in them if
you let them. Sharing a window makes a saved share like any other (see
A saved share above), so everything said there holds for it.

1. Choose Share → Share This Window…. kakel makes a share of this
   window, for one-time links, asking you each time, through the
   default relay, where the guest can type. Its page opens in the
   Sharing pane, in a window of its own when the Sharing pane is not
   open yet. With no relay set up, the page says what it needs.
2. kakel turns the share on, gives the relay the page the guest opens,
   if it does not have it, makes a one-time link and copies it. Share
   This Window… again on the same window goes back to the same share and
   makes a new link.
3. Send the link to one person. It works once, and expires after 15
   minutes if nobody joins with it. Opening it uses nothing up: pressing
   Join does.
4. When the guest joins, kakel asks you, with the name the guest wrote,
   the address they came from and their browser. Anybody can write any
   name, so check with them if you are not sure. Press Allow or Refuse.

On the share's page you can change any of it at any time: Watch or
Type, Size set by, Keep while away, and folders to give with Look or
Change. New Link makes another link, for another guest.

Come back from another tab, under One-time links, is off to begin with.
With it ticked, a guest let in by a link can open the same link again in
a new tab of the same browser, from a bookmark or a phone's home screen,
or in the same kakel, and come straight back in, with nothing asked.
Their browser then keeps their key past the tab, so anyone with the
guest's device gets back in as the guest. Unticked, no new tab gets in
from that moment, and the key leaves the browser the next time the
guest's page is connected. Without it, a guest who closes the tab needs
a new link.

The guest sees the terminals of that window and nothing else: no other
window, no settings and no dialogs, and no files unless you give a
folder. Of a pane that is no terminal they see what kind it is. A
terminal you open in the window later, or move into it, is shared too.
One that you move out of the shared window, or close, is gone from the
guest's page at once. A terminal running a command is called Command
there, as a command line may hold a password.

A guest who can type can do anything you can in those terminals.
Whoever runs the relay could see everything: the page the guest opens
comes from it.

While the window is shared:

- The share's chip on the menu bar shows the share's name, or
  "Sharing · 2 on" with several shares on. A click on it opens the
  share's page.
- Each guest in the window has a row in its sidebar, under this
  computer: "Guest: Bob", in this window. A click opens the share's
  page, and its × puts them out.
- Each terminal a guest sees has a gold ring, bright round the one the
  guest is in. The guest's name is on that terminal's tab.
- Stop Sharing Window, in the Share menu, turns off every share that
  gives the window. Off is a pause: the share keeps all it has, and
  turning it on again lets people in as before. When a share gives
  more than this window, such as other windows or a folder, kakel asks
  first, naming them, as they stop too.
- Closing the window turns its share off. Share This Window… on another
  window takes that share again, with its settings, instead of making a
  new one. Nobody is in it then, so its made-up name follows the new
  window; a name you typed stays. A share left on for a window of the
  last run is turned off as kakel starts, as that window is gone too. A
  window from a layout is the exception: its share stays on and waits
  for the window to open again with its layout.
- This is only for a share Share This Window… made. Once you change who
  it lets in or what it gives, it is your own: closing the window leaves
  it on, and Share This Window… never takes it for another window. Nor
  does it take a share you set up yourself in Sharing.

**Sizes.** With Size set by: Them, the default, the guest's page sets
the size of each terminal it shows, at the page's own text size, and the
program is resized to it. Your pane then shows the program at the
guest's size from the top left. The rest is hatched, with "Sized for
Bob's page" in it. A terminal is never made smaller than 20 columns by
3 rows. A guest can always make it 160 by 50, and otherwise up to 3
times your pane each way, never past 400 by 200. All the terminals of a
share have at most 200,000 cells between them, and all those guests
size keep at most twice the history they would at your sizes. You take
3 sizes from a page at once, then one a second for each pane, and at
most 4 a second for the share. A size larger than your pane is drawn
smaller to fit it. With two guests on one terminal it takes the smaller
of their sizes. A terminal that another kakel watches keeps that
kakel's size. With Me, the terminals keep your sizes, and the guest sees
your window whole, at one size, scaled to fit their page. Me, the guest
leaving, the share ending, the pane moving out of the window, or 10
seconds without a connection give your sizes back.

**Files.** Add Folder… on the share's page gives a folder, with what
the guest may do in it:

- Look: list folders, read and download files.
- Change: also upload, create folders, rename, move and delete.

The guest reaches the folder and what is under it, and nothing above
it. No path, `..` or link leads out. They are told the folder's name,
never its path. Each request is checked against the share as it is at
that moment, so going down to Look stops what was open for more. The
guest cannot open anything with a program on your computer, and has no
Trash. On Windows a folder can't be renamed or moved while it is
shared.

A guest can't give a file or folder a name that could hide what it is:
none with control characters, characters that can't be seen or that turn
text round, more than two marks on a letter, two spaces together, a
space first or last, a dot last, or letters not written in Unicode's one
composed way (NFC). On Windows each file a guest writes gets the Mark of
the Web, so Windows treats it as downloaded from the internet: it warns
before running it, and Office opens it in Protected View.

The Window Log keeps every upload, file read, rename, removal and new
folder, run together where there are many, and at most 20 lines a minute
for each share. An upload is one line, with the file's own name. A read
is said as read: the file manager reads a file to preview it as it reads
one the guest saves, and your computer can't tell them apart. An upload
that replaces a file of yours says so, and one the guest never finished
says so by its folder. It also says when a file the guest writes stays
open for more than 2 seconds, and when a file is never closed.

**Coming back.** A guest who loses the connection, or reloads the page,
comes back by itself, also when the relay was restarted meanwhile. A
phone that locks or puts the browser in the background loses it too.
Keep while away says for how long: 30 minutes, the default, 8 hours, or
Until I stop. The guest's page waits as long, also while your kakel is
away from the relay for a while. The key lasts only as long as the
guest's tab: opening the link again in a new tab does not bring them
back in.

A guest is put out when you turn the share off, when you disconnect
them, when they leave, and when kakel exits. A window link made by
kakel up to v0.12.2-beta.28 still joins, in a browser or in kakel.

### As the guest

Open the link in a current Chrome, Edge, Firefox or Safari, on a computer
or a phone. Write your name and press Join. The window opens once the
host allows you, with the host's panes, tabs and theme. Your tabs follow
the host's until you pick one, click in a terminal or type. From then you
have your own, and Follow <host> on the bar takes you back to following
the host. The bar and the browser tab have the title of the pane you are
in.

On a computer, arrange the panes as you like, as in kakel. Drag a tab
to another pane's tabs to join them, or to a pane's side to split it,
and drag a divider. Close a tab with its × or a middle click: it closes
on your page alone, and the host keeps the pane. From then the panes
stand as you have them, and a pane the host opens joins the tabs it
stands beside at the host's. Arrange like <host> on the bar puts the
host's arrangement back, closed tabs too. While you follow the host, a
tab you closed comes back when the host goes into it. Your arrangement
is your page's alone: reload the page and the panes stand as the host's
again. On a phone the panes stand one at a time, as below, and do not
move.

Where the host chose Size set by: Me, their window is drawn whole, at
one size, scaled to fit your page, in a frame. Where it would be too small to read, the
panes fill your page side by side instead, on a phone one at a time.
Your pane has a gold ring, and the
host's a thin blue line with the host's name on its tab. Where the host
chose The guest, the panes fill your page at its own text size, and the host's programs
take that size. A pane another kakel sizes says "Sized by <host>".

- The bar says who shares the window, and whether you can type or only
  watch. Typing while you only watch shakes it, and lights the pane's
  edge.
- Copy and paste as in kakel: Ctrl+Shift+C and Ctrl+Shift+V, Ctrl+Insert
  and Shift+Insert, Cmd+C and Cmd+V on a Mac, or a right click. A paste
  of several lines is asked about first.
- Shift+Page Up and Page Down, and the wheel, scroll back through what
  your page has been shown.
- Full screen gives the terminal more of the browser's own keys: see the
  button on the bar. In full screen the bar folds away, and only the tabs
  stay at the top, with Exit Full Screen at their right end. On a phone
  the tabs sit beside the camera, and the text stays clear of it.
- On a narrow page one pane shows at a time, with a tab for each. With a
  finger, so does a phone on its side, and there is a row of keys a
  phone's keyboard has not: Esc, Tab, the arrows, … and a wide Enter.
  … opens a second row: Ctrl, Alt, Home, End, PgUp, PgDn, and Smaller
  Font and Larger Font. A tap is a click. A finger held
  selects the word under it, or keeps the selection it is in, takes in
  more as it moves, and opens the menu as it lifts.
- Where the terminals are sized for your page, Smaller Font and Larger
  Font, or two fingers pinching on a terminal, change the size of its
  text, and the program is resized to fit. Your browser saves the size
  for next time. Where the host sets the size, the text fills the pane
  at the host's size, and the two keys are off.
- A phone's keyboard opening or closing resizes the program once, after
  the keyboard has stopped moving.
- What you type in a pane that is still opening is typed once it has. If
  the connection goes first, none of it is, and the page says so.
- A lost connection comes back by itself, and so does a reload, for as
  long as the host keeps the share. Opened in two tabs, the window is in
  the one opened last, and the other has Use Here. Where the host lets
  you come back from another tab, opening the link again in a new tab of
  the same browser, or from the home screen, brings you straight back
  in.
- Leave ends your part for good. To come back you need a new link.
- A Files pane shows the host's shared folder in a file manager, with
  Look or Change, and "Not shared" with None. It opens in the folder the
  host's pane shows, when that is inside the shared one. Download a file,
  or a folder as a zip. With Change, upload with the Upload files button
  or by dropping files on the pane. A download over 512 MB is refused in
  a browser that holds downloads in memory instead of writing them to
  disk as they come.

### As the guest, in kakel

If you have kakel, you can open any share's one-time link in kakel, not
the browser: a shared window's, or any other share's. Any of these joins
it:

- Paste the link into Share → Connect to Another kakel….
- Type or paste it into the launcher or the palette, and pick Join
  Share.
- Start `kakel -join <link>`. A kakel already running is handed the
  link, as with `-files`.
- On the guest's page in a browser, press Open in kakel. It shows on a
  computer with Windows or Linux and a mouse, not on a phone or a Mac.
  The page hands kakel a `kakel://` link, which the kakel installer
  registers. It then says Opened in kakel, or Sent to kakel when it
  can't tell, or kakel may not be installed, with Download kakel. Each
  has Join Here, to join in the browser after all. The page does not
  join while it waits, so the link is still unused when kakel gets it.

kakel asks for your name, with "Through <relay host>" beside it, and
joins when you press Join. A link from outside kakel never joins by
itself: the question opens on Cancel, so a stray Enter joins nobody.
The host's question says "kakel <version> on <system>" where a
browser's says the browser.

The share then stands in the Machines pane under **Shared with you**,
as a card with the host's name. Its line says how it stands: "through
<relay host>" once you are in, "waiting for <host> to let you in", or
"connection lost · reconnecting". Its tags say what you may do: *Can
type* or *Watch only*, *Files: look* or *Files: change*, and *Size:
you* or *Size: <host>*. Under it are the host's panes: one open here is
listed as any pane is, and one that is not says "open in a tab".

As you are let in, the pane the host is in opens here. The host's panes
are ordinary kakel panes: split them, put them in tabs, move them to
another window, save them in a layout, and, where you can type, hand
them to your own agent. Close Pane closes one here alone: the host
keeps it. The card's menu, and the Pane menu while one of the share's
panes is in front, have Arrange like and Follow:

- **Arrange like <host>**, which puts the share's panes as the host
  has them, opening those not open here.
- **Follow <host>**, a tick: the pane the host is in comes to the
  front, opened where it is not open.
- On the card's menu, **Open Folder**, where the host shares one: the
  folder in a Files pane. Where the host runs another version of kakel,
  the card's menu also has **Open in Browser**.
- **Leave <host>'s Share**, which ends your part for good. Turning the
  card's switch off does the same.
- In the Pane menu, **Share with Agent**, where you can type, and who
  sets the size.

A share's terminals follow no links and change nothing on your
computer, and kakel hands them no file of yours. Copy and paste by hand
work with your clipboard. The share's Files pane downloads and uploads
through the system's own dialogs, and opens files only in kakel's
viewer: no Open with, no Show in folder. On Windows a download gets the
Mark of the Web, as a browser's does. A lost connection comes back by
itself, and the panes show again where they were. Where the host lets
you come back from another tab, kakel keeps the key in its own folder,
so the link opened again after a restart comes straight back in. Once a
share has ended, its card has Join Again, where the host lets you back,
and Remove.

The host's kakel and yours must speak the same version of the share's
wire. If they don't, the card's line says "The host runs an older kakel" or
"The host runs a newer kakel", and its menu offers Open in Browser.
That opens the link, still unused, in your browser, where the page
always matches the host.

## Running a relay

A relay is a web server, over HTTPS, that brings windows to people's
browsers: share links and the web client. Your own computers and phones
meet at your network's hub instead: see [Your kakel
network](#your-kakel-network). One server can run both.

A relay joins two kakels that cannot reach each other: both
reach the relay instead, over WebSockets on HTTPS, which gets through
HTTP proxies. It runs on a server with no screen:

    kakel -relay -domain relay.example.com

That gets a certificate from Let's Encrypt, so ports 443 and 80 must be
reachable. Behind nginx or Caddy doing HTTPS, run it on plain HTTP
instead and point the proxy at it, passing WebSocket upgrades:

    kakel -relay -listen 127.0.0.1:8080

It prints its URL, ending in `/k/` and a secret. Without the secret the
relay answers nothing, so keep the URL to the people who should use it.
The secret is kept in `relay_secret` in kakel's private directory (or
`-dir`); `-new-secret` makes a new one and the old URL stops working.

To run it as a systemd service, add `-install` to its options: it
writes the unit and says how to start it. See [Setting up your network
hubs](#setting-up-your-network-hubs).

The relay only carries bytes. The two kakels speak SSH to each other
through it, so it cannot read what passes, and the one connected to
still lets in only the keys it lists.

A relay also serves windows shared with a link, under `/s/`. It has to
be the kakel of the release that shares them or a newer one: to update
it, replace the program and start it again with the same options. Its
secret and URL stay, Everything comes back by itself, and so do the
windows shared and their guests. The links do not hold the secret. A
proxy in front of the relay has to:

- pass on everything under the relay's address, `/s/` and what follows it
  too, and not `/k/` alone;
- pass on the Host header and WebSocket upgrades;
- add the caller's address to `X-Forwarded-For`, as Caddy does, and
  nginx does with `proxy_set_header X-Forwarded-For
  $proxy_add_x_forwarded_for`. `X-Real-IP` is not read: a proxy that
  sets only it passes on whatever `X-Forwarded-For` the caller sent.

The relay believes those headers only from a proxy it trusts: one on
the same machine, unless `-trust-proxy` names others, as
`-trust-proxy 10.0.0.2` or `-trust-proxy 10.0.0.0/8`. Anyone else can
send them with whatever they like in them. When the relay cannot tell a
guest's address, it says so to the kakel shared with, rather than
handing on the proxy's own: everyone with that address would count as
one, and a group joining at once would see the later ones turned away.

A share that signs people in with kakel's own sign-in, rather than as a
window shared with a link, needs a relay from this release or newer.
An older one is said to need updating.

A kakel that shares a window gives the relay the page its guests open.
The relay takes only one signed with kakel's release key. `-allow-unsigned`
takes any, for trying a kakel you built, and lets anyone with the
relay's URL put a page of their own on its domain. To try one on this
machine alone:

    kakel -relay -allow-unsigned

Its URL is then `http://127.0.0.1:8080/k/` and the secret it prints.

### An older hub: kakel -relay -network-listen

`-network-listen` runs a hub as well, the older kind: the one your own
computers use to find each other and keep their shared config. It answers
only the kakels in your network. A new hub on a server runs with `kakel
-serve -hub` instead: see [The hub on a server](#the-hub-on-a-server).

    kakel -relay -listen 127.0.0.1:8080 -network-listen :7443

Given alone, with no `-listen` and no `-domain`, it runs without the
public relay. It listens straight on that port, not behind a proxy: a
port forward on a home router has to point at it. It prints the port
and its fingerprint, as `SHA256:…`. Check that fingerprint when kakel
shows it while making the network.

`-wireguard-listen :51820` beside it lets your phones in too, through
the WireGuard app: see [Phones on your
network](#phones-on-your-network). It needs no root. WireGuard is a
tunnel: an encrypted way in, here from a phone to the hub. It runs
over UDP, so the hub has a UDP port beside its TCP port.

It speaks TLS 1.3 with a key of its own, kept in `network_tls.pem` in
`-dir`. Your network's roster pins that key, so keep the file. A
caller that does not name the hub as kakel does gets the connection
closed without a byte. One that names it but shows no key of your
computers fails the handshake. So a scanner learns only that the port is
open. The name it checks travels in the clear, so anyone watching the
network between a kakel and the hub can read it: it hides the hub
from scanners, not from someone who watches the traffic.

A new hub belongs to no network yet. When it starts it prints a
claim token, as `abcd-efgh-…`. Give it to kakel when making the
network: the first roster a hub takes must carry it, and it works
once. Each start makes a new one, and so does

    kakel -relay -network-claim

which prints it and stops. Until a token is waiting, nobody gets past
the handshake of an empty hub.

It keeps the roster in `roster.json`, the sealed config in
`records.log`, and the network's data keys in `keys.json`, beside the
key. Each data key in `keys.json` is wrapped for your computers and the
recovery code, so the hub cannot open it. It cannot read the config,
and it holds no key that could add a kakel: each kakel checks every
roster version itself. Once it has taken a roster it writes
`network_owner` beside the key: which network it belongs to, the first
roster version it took, and the network's recovery key. Keep it with the key. A hub
that lost `roster.json` and `records.log` but kept `network_owner`
takes back that network's roster from the first of your computers that
reaches it, with no token: from the first version it took, or from a
version the recovery code vouched for. To give the hub to another
network, remove `network_owner` and start it again for a new token.

A hub added later starts from the roster version it was given. It
cannot help a fresh kakel recover with a code made for an older version.

**What to back up.** Keep these files from the hub's `-dir`
together:

- `network_tls.pem`: the hub's key. The roster pins it, so a hub
  that lost it is a new hub to your computers.
- `network_owner`: which network the hub belongs to.
- `roster.json`: the roster.
- `records.log`: the sealed config.
- `keys.json`: the data keys. Without it, the keys of older epochs are
  lost: the hub keeps each one wrapped for your computers and for the
  recovery code, so a kakel that joins later, or a recovery with the
  code, can't open records sealed in those epochs and not sealed again
  since. An epoch is the time between two new data keys: removing a
  kakel or replacing a kakel's keys starts a new one.
- `wireguard_key`, if phones use the hub: its WireGuard key. Every
  phone's code for this hub names it, so a hub that lost it lets no
  phone in until you scan that code again. See [When a key is
  lost](#when-a-key-is-lost). Keep it to yourself: whoever reads it can
  pose as this hub to your phones.
- `door_key`, if it takes kakels over UDP: see [Over UDP
  alone](#over-udp-alone). Once the roster names the network's door
  key, the hub takes it back from your computers, so a lost `door_key`
  costs nothing then.
- `relay_secret`, if it runs a public relay too.

`network_claim` needs no backup: it holds only the hash of a claim
token not yet used, and the next start makes a new one.

### Setting up your network hubs

Run the network hub at home first, and on picard (or any server of
yours) second. Each needs one TCP port that the internet reaches. The
examples use 7443; any free port works, but it stays fixed, since the
port forward and your network's roster name it.

For phones, each also needs one UDP port that the internet reaches. The
examples use 51820. Pick another if the box runs a WireGuard of its own
there. It stays fixed too, since every phone's code names it. With no
phones, leave out `-wireguard-listen` and the UDP lines below.

Two commands help. `-install` writes a systemd unit that runs the hub
with the options given beside it, and stops. `-check` tests a hub
from outside:

    kakel -relay -check home.example.net:7443 -fingerprint SHA256:…

It says one of these:

- **cannot be reached**: no connection. Check the port forward, the
  firewall, and that the name points at the right address.
- **did not answer as a kakel hub**: the port is open, but no
  hub with that fingerprint answers. The fingerprint is wrong, or
  something else listens on the port.
- **answered with fingerprint …, not the one given**: another program,
  such as a web server, answers there. Do not use it.
- **unclaimed**: your hub, waiting for its claim token.
- **claimed**: your hub, and it turned away the check's made-up key.
  That means it belongs to a network, or it belongs to none but no
  claim token waits: the token printed was used or replaced. For the
  second, start the hub again, or run `kakel -relay -network-claim`,
  for a new token.
- **holds no roster**: your hub belongs to a network but lost its
  roster. It takes it back from the first of your computers to reach it.
- **the check could not finish**: your hub answered, but then timed
  out, dropped the connection, or said it was busy. Try again; if it
  goes on, read the hub's log.

Without `-fingerprint` it only says whether the port is open. It asks
the hub nothing a stranger could not, so it works from anywhere and
shows strangers nothing new. It exits with an error when the hub
cannot be used, so a script can tell.

**At home.** On the box that will run it, a Linux machine that stays
on:

1. Install and start it as a service of your own:

        kakel -relay -network-listen :7443 -wireguard-listen :51820 -install
        systemctl --user daemon-reload
        systemctl --user enable --now kakel-relay
        sudo loginctl enable-linger "$USER"

   `-install` writes `~/.config/systemd/user/kakel-relay.service`.
   The unit names `-dir` as a full path, so the hub finds its key
   whatever folder it starts in. `loginctl enable-linger` keeps it
   running when you are logged out. After you update kakel, restart it
   to run the new program: `systemctl --user restart kakel-relay`.
2. Read its fingerprint and claim token:

        journalctl --user -u kakel-relay -e

   Each start prints a new token, and the old one stops working, so use
   the last one printed (`-e` jumps to the end). Or print a new one with
   `kakel -relay -network-claim`, as in step 7.

   With `-wireguard-listen` it also says this, and the key's public half:

        kakel hub: WireGuard for phones on UDP [::]:51820, port 51820, its public key …

   `WireGuard serves no phones`, with a reason, is normal until you have
   added the hub's WireGuard to the network. You need not copy that
   key: kakel asks the hub for it.

3. Give the box a fixed address on your home network: a DHCP
   reservation in the router does it.
4. Forward the port by hand in the router's admin page: TCP port 7443
   from the internet to port 7443 on the box. kakel does not ask the
   router for it (no UPnP, no NAT-PMP). If the box runs a firewall of
   its own, open the port there too, as with ufw:
   `sudo ufw allow 7443/tcp`.

   For phones, forward UDP too: UDP port 51820 from the internet to the
   same port, 51820, on the box. Routers list TCP and UDP apart, so this
   is a second line. In the box's own firewall: `sudo ufw allow
   51820/udp`.
5. Give your home a name that finds it. If your internet provider
   gives you a fixed address, point a name at it. If not, use dynamic
   DNS: a name your DNS provider, or a free service, keeps pointing at
   your home's address, kept up to date by the router or a small
   program on the box.
6. Check it from outside, as from a phone on mobile data with its
   hotspot on. Inside your home the check may fail even when all is
   well: many routers do not loop the port forward back in.

        kakel -relay -check home.example.net:7443 -fingerprint SHA256:…

   It should say **unclaimed**.
7. Make the network in kakel, and give it the hub's address,
   `home.example.net:7443`, and its claim token. Check the fingerprint
   kakel shows against the one the hub printed. The token works
   once. When it is lost or used up, print a new one, with the `-dir`
   from the unit's `ExecStart` line:

        kakel -relay -network-claim -dir <the relay's -dir>

8. Check again. It should now say **claimed**.

`-check` tries the TCP port alone. WireGuard answers nothing to a
stranger, so a port scan can't tell whether the UDP port is open. kakel
tries it for you as you [add a phone](#add-a-phone).

**A hub that runs already.** Update its program first: one from before
phones doesn't know `-wireguard-listen`. Then write its unit again, with
the options it had and the new one. `-install` replaces a unit it wrote
itself. Give `-dir` again if you gave it before, or the hub starts
with none of its files. Its fingerprint and its network stay as they
are.

    kakel -relay -network-listen :7443 -wireguard-listen :51820 -install
    systemctl --user daemon-reload
    systemctl --user restart kakel-relay

Open the UDP port, as in step 4.

**On Windows or macOS.** The hub runs there too, but `-install` is for
Linux alone. Start it in a terminal and leave it running, or have the
system start the same line with the computer:

    kakel -relay -network-listen :7443 -wireguard-listen :51820

It prints its fingerprint, its claim token and the UDP line there. The
port forwards in the router are the same two. In the computer's own
firewall:

- **Windows**: let both ports in, in a PowerShell run as administrator:

        New-NetFirewallRule -DisplayName "kakel hub" -Direction Inbound -Action Allow -Protocol TCP -LocalPort 7443
        New-NetFirewallRule -DisplayName "kakel hub, phones" -Direction Inbound -Action Allow -Protocol UDP -LocalPort 51820

- **macOS**: its firewall goes by program, not by port, and is off
  unless you turned it on. If it is on, let kakel in:

        sudo /usr/libexec/ApplicationFirewall/socketfilterfw --add "$(command -v kakel)"
        sudo /usr/libexec/ApplicationFirewall/socketfilterfw --unblockapp "$(command -v kakel)"

A computer that sleeps takes its hub with it.

**On picard, beside Caddy.** picard already runs the public relay for
share links: `kakel-relay.service`, with `-listen 127.0.0.1:8087 -dir
~/kakel-relay`, behind Caddy. Left as it is, it keeps working as before:
it runs no network hub until `-network-listen` is added.

The network hub listens on its own port, straight on the internet,
not behind Caddy. Caddy would end the TLS itself, and kakel would see
Caddy's certificate rather than the one it pins. Pick a port Caddy does
not use, as 7443, and open it in picard's firewall if it has one (with
ufw: `sudo ufw allow 7443/tcp`). For phones, open the UDP port too:
`sudo ufw allow 51820/udp`. Many providers of rented servers have a
firewall of their own, in their web panel: open both ports there too.
Caddy has no part in the UDP port. Then either:

- **Add it to the hub that runs.** Open the unit with
  `sudo systemctl edit --full kakel-relay`, add
  `-network-listen :7443 -wireguard-listen :51820` to the end of its
  `ExecStart` line, and
  `sudo systemctl restart kakel-relay`. One program then does both
  jobs, and keeps the network hub's files in `~/kakel-relay` beside
  `relay_secret`.
- **Or run a second unit** for the network hub alone, beside the
  first:

        sudo ~/kakel-relay/kakel-relay -network-listen :7443 -wireguard-listen :51820 -dir "$HOME/kakel-network-relay" -install -system -name kakel-network-relay
        sudo systemctl daemon-reload
        sudo systemctl enable --now kakel-network-relay
        sudo journalctl -u kakel-network-relay -e

  `-system` writes the unit to `/etc/systemd/system`, to run as the
  user who ran sudo. It needs `-dir`: under sudo, kakel's own folder
  would be root's. `-install` never writes over a unit it did not
  write, so it cannot change `kakel-relay.service` by mistake; `-name`
  gives the new unit a name of its own.

picard has no kakel installed. It runs `~/kakel-relay/kakel-relay`, a
program that is the hub alone, built from a small `main` that calls
`relay.Main`. Either way, rebuild that program first from a kakel
release that has the network hub, or it does not know
`-network-listen`, `-wireguard-listen`, `-install` or `-check`. The full path is needed:
sudo looks for programs only in its own list of folders. On a machine
with kakel installed, name kakel the same way:
`sudo "$(command -v kakel)" -relay …`.

After you update the program, restart the hub to run the new one:
`sudo systemctl restart kakel-relay`, and `kakel-network-relay` too if
you made it.

A `-system` unit prints its claim token to the system journal. Members
of the `adm` and `systemd-journal` groups can read that, so on a shared
server give the token soon, or print a new one when you are ready:
`~/kakel-relay/kakel-relay -network-claim -dir "$HOME/kakel-network-relay"`.

picard needs no port forward or dynamic DNS: it has a name already.
Check it as at home, with `picard.example.net:7443` and its own
fingerprint. It prints its own claim token. Give it on a laptop or
desktop of your network: Settings › Network › Every hub, in order › **Add a
hub…** asks for picard's address, as `picard.example.net:7443`, its
fingerprint and that token. See [The network's
hubs](#the-networks-hubs) below.

### Over UDP alone

A network hub started with `-wireguard-listen` lets your computers in
on that same UDP port too, over QUIC. QUIC is a way to run encrypted
connections over UDP. So the hub needs one port forward, UDP, and no
TCP port. It is on by default;
`-network-quic=false` turns it off.

The hub keeps its key, `network_tls.pem`, as before, and checks one
more thing first: a door key, kept in `door_key` in `-dir`. Every
datagram a kakel sends carries a short tag made with it. The hub
answers nothing without the tag, so a scan of the UDP port learns
nothing. Once your network's roster names a door key, the hub takes it
and writes it over its own. Back up `door_key` with the other files.

When it starts, the hub prints its UDP port, and its door key while
no network has claimed it:

    kakel hub: QUIC for your computers on UDP [::]:51820, port 51820, its door key …

Once claimed, it says only where the key is kept, so the key doesn't
land in the journal at each start: `… its door key kept in
/path/to/dir/door_key`. `kakel -relay -network-claim` prints it again
in the claim line.

`-network-host home.example.net` tells the hub its public name.
Give several, comma separated, up to 8. An admin kakel copies them into
the roster, so kakels elsewhere know where to find it. Without it, the
admin kakel uses the name your computers reach the hub by over TCP. A
new hub set up on UDP alone needs it, or its public name typed when
the network is made.

How a kakel reaches a hub. It tries the hub's addresses at home and its
public names at once, over UDP. Where the roster says the hub has TCP
too, it tries TCP half a second later. The first connection whose
certificate is the pinned one wins, and the next time the way that won
goes first. UDP goes straight to the hub, past any proxy set for TCP.
At home, a kakel finds the hub with one datagram sent to the whole home
network, which only that hub answers: so a hub whose home address
changed is found again. After sleep, or on another network, the next
try starts afresh at once rather than waiting for the old one to time
out.

When the hub can't be reached, kakel says: *No answer over UDP: the
hub is off, its port is not forwarded to it, or this network blocks
UDP. kakel can't tell which from here.* It says so on the hub's row
in Settings › Network › Every hub, in order, and in the Window Log. The cards of your
other computers in Machines then say *Can't reach the hub, last seen 18:40*,
since nothing tells whether they are on. One you are connected to at home
still says that it is online. Some networks,
as at hotels and some offices, let no UDP out. There, a hub that keeps
its TCP port still works; one on UDP alone does not, until you are on
another network.

**A new hub on UDP alone.** Set it up at home as in [Setting up your
network hubs](#setting-up-your-network-hubs), with these changes:

1. Start it with its public name:

        kakel -relay -network-listen :7443 -wireguard-listen :51820 -network-host home.example.net -install

   `-network-listen` still names a TCP port. Leave it unforwarded.
2. Forward UDP port 51820 alone, from the internet to 51820 on the box.
   No TCP line.
3. The hub prints one line beside its claim token:

        kakel-claim udp=… host=home.example.net port=51820 fingerprint=SHA256:… door=… token=…

   With `-install`, the hub runs as a service, and the line is in its
   log: `journalctl --user -u kakel-relay`. Each start of the hub
   makes a new token, so take the newest line. For a fresh one without
   a restart, run `kakel -relay -network-claim` with the same flags the
   service runs with, as
   `kakel -relay -network-claim -network-listen :7443 -wireguard-listen :51820 -network-host home.example.net`.
   It prints a whole new line, and the one printed before stops
   working.

   On a laptop or desktop on the same home network, open Settings ›
   Network › **Create a network**. In the step Hub, pick **Another
   computer of mine**, and paste the whole line into the field for the
   line. Type its name on the internet too if the line has none. kakel
   claims the hub over your home network.
4. Invite and join your other computers as in [Add a computer](#add-a-computer).
   A kakel somewhere else joins over UDP.

An invite to a network whose hubs are all on UDP alone starts
`kakelnet2.`, not `kakelnet1.`. A kakel too old to reach such a network
says the invite is from a newer kakel, and to update.

**Move a network you have to UDP alone.** Do it in this order. Each
step keeps the network working.

1. Update kakel on the box that runs the hub, and restart the hub.
   It needs `-wireguard-listen`: if it has none, add it as in [A hub
   that runs already](#setting-up-your-network-hubs), with
   `-network-host home.example.net` beside it. The hub keeps its
   fingerprint and its files.
2. Forward the UDP port, as in step 4 of the set-up at home, if phones
   didn't need it already.
3. Update kakel on a laptop or desktop with the network's admin key.
   Settings › Network › Every hub, in order shows **Let kakels in over UDP** on the
   hub's row. Click it, and say yes. It writes the hub into the
   roster. Your computers keep using TCP too.
4. Update kakel on each of your other computers. A kakel not yet updated
   keeps working over TCP, and passes the hub on in the roster.
5. Try UDP from outside your home: put a laptop on your phone's
   hotspot, open kakel, and see the hub answer. Until a kakel has,
   **Stop using TCP…** says so and asks you to try first.
6. When they are all updated, click **Stop using TCP…** on the hub's
   row. Your computers then use UDP alone for it, and new invites start
   `kakelnet2.`. Make a new recovery sheet when kakel says that yours is
   old: a recovery over UDP needs the door key that stands on it (see
   [Everything is lost](#everything-is-lost)).
7. Remove the TCP port forward from the router. A kakel still on the
   old release can't reach the hub from then on. **Use TCP again…**
   undoes step 6, while the port is still forwarded. A kakel that
   can't reach the hub over UDP from where it is still tries the TCP
   port, 5 seconds after UDP, as long as the hub's own address is in
   the roster. So a kakel that was away learns of **Use TCP again…**.

**When the hub's address changed.** At home kakel finds the hub again
by itself. From outside, when the name in the roster no longer leads to
it, the hub's row says it can't be reached and has a field: **The
hub's new address**. While the hub answers, the field is behind the link
**The hub's new address…** in its row, as after **Take over anyway**
below. Type a name or address there, with its port if it changed, and
click **Connect**. kakel tries it, keeps it when the hub
answers there with its pinned key, and on an admin kakel puts it first
in the roster. On a server, start kakel with it:

    kakel -serve -hub-at home.example.net:51820

`-hub-at ''` takes it away again.

Phones need nothing new: their WireGuard code names the hub's public
name and its UDP port.

### The hub on a server

A home server, a NAS or a rented box can be your network's hub, run by
`kakel -serve`. It needs one UDP port and no TCP port, and no relay.
Install kakel there, and start it:

    kakel -serve -hub 24873 -hub-name home.example.net -install

- `-hub` names the hub's one UDP port. Forward it on the router to this
  computer, as UDP, from the same port outside.
- `-hub-name` is its public name or address, so your computers elsewhere
  find it. Give several, comma separated, up to 8. Leave it out for a
  hub reached at home only. A server with no private address, as a
  rented box, needs it: a line with no address is refused.
- `-hub-tcp` has it also listen on TCP, at the same port, for kakels on
  networks that block UDP. Forward the TCP port too.
- `-install` writes the service and starts it: see [As a systemd
  service](#as-a-systemd-service).

With no network yet, it prints one line that starts `kakelhub1.`. The
line holds where the hub answers, its fingerprint, its door key, its
claim token, and this kakel's own keys. On a laptop or desktop, paste
it into Settings › Network › **Create a network**, in the step Hub under
**Another computer of mine**. kakel asks first, and shows the hub's address and the device
key of the server's kakel. The server printed that key with its line:
check that they are the same. Then the hub is claimed, and the server's
kakel is one of your computers, as a server: it reads the network from its
own hub, and your laptops see its card. The hub refuses a line that
names another kakel than its own.

The line stays good until it is used, also when the service restarts.
It is printed once, in the terminal you typed the command in. Anywhere
else it isn't: a service's log, a container's, a file or a pipe say only
that the hub waits to be claimed, so the token doesn't land in a log. To
see the line again:

    kakel -hub-claim

Once the hub is claimed, `kakel -hub-claim` says it belongs to a
network, and there is no line to print. A line works once: a hub claimed
already soon stops answering to it, so kakel can't always tell a used
line from a hub that is off, and says both.

The port, the names and TCP go into the network as the hub is claimed,
and your computers go by what the network says. Start the hub with another
`-hub`, `-hub-name` or `-hub-tcp` later, and it says in its log what the
network has instead, and what to do.

Was the claim cut off halfway? Paste the same line again, and it goes on
from there.

**A second hub.** In a network that has a hub, start the second one the
same way on another server, and paste its line into Settings › Network ›
Every hub, in order › **Add a hub…**. The roster names it after the hubs it has, and
its kakel joins. Your computers then meet at either. A server already in
the network can run a hub too: start it with `-hub`, and paste the line
it prints the same way.

The hub keeps its files in `hub` in kakel's private folder: its key,
door key, WireGuard key and the network it holds. Back them up with
the rest.

### Another computer as the hub

Settings › Network › **The hub** says which computer is the hub. A laptop or
desktop can take its place there. Afterwards, forward the UDP port on
your router to the new hub, and no longer to the old one: on the router
where the new hub is, if that is another place. The new hub keeps the old
one's port and public name.

**The hub still runs.** On the computer that is to be the hub, click
**Move the hub here…**. The old hub says yes to the change, so nobody is
asked anything. Your computers find the new hub by themselves, and your
phones keep their codes. The old hub stops and deletes its hub folder.
If kakel is closed halfway, the move goes on when it starts again.

**The old hub answers, but won't give its place up.** A hub whose program
was changed, as on a server somebody broke into, may say no to the move,
or never finish it. kakel then says so, and offers **Take over anyway**.
A hub that is only slow is not offered as refusing: kakel offers it at
once only when the hub said no, and else after the move has failed for 2
minutes while the hub answers. Take over anyway goes on as **Make this
computer the hub** below, with two changes. It takes your recovery sheet:
without it, there is no way past a hub that answers. And the list it signs
leaves the old hub's computer unticked, so it is removed. Tick it again if
it is yours and only broken. Somebody without your sheet can't do this,
and the old hub can't undo it: the change is signed by your sheet.

The old hub never tells your other computers. Each looks for a new hub by
itself, soon after kakel starts and then every 10 minutes, and finds it:

- at home, on the new hub's LAN;
- away, once the hub's name leads to the new hub, or once you type the
  new hub's address there: in Settings › Network, under Every hub, in
  order, click **The hub's new address…** in the old hub's row, type it,
  and click **Connect**;
- a server, as away, or with `kakel -serve -install -hub-at`.

Until then the network may go two ways: those that haven't heard of the new
hub keep to the old one, and don't see what the others do. Only the
computer you used the sheet on tells the old hub, for up to a week, and
nothing that changes after. If it was healthy after all, it stands down. One
that answers and goes on, as a thief's, is called no more: each call would
show it where that computer is. The computers that were with a hub that stood
down find it gone: type the new hub's address on them, as above. Your phones
need new codes, as below: their old codes lead to the
old hub. If kakel is closed before the sheet is used, nothing changed:
click **Move the hub here…** again. Closed after, this computer is the
hub as kakel starts again.

A computer that runs an older kakel doesn't look for a new hub while the
old one answers. Update it first, or type the new hub's address on it as
above.

Use the sheet on one computer only. On two at once, each signs a change of
its own and becomes a hub, and kakel says that your network went two ways
once the two sides meet. Neither sheet can settle that, as both were used.
Choose the side to keep. On each computer of the other side, its hub too,
click **Leave…** in Settings › Network, and join again with an invite from
the side you keep. Its phones need new codes from the side you keep.

**The hub is dead, stolen or gone.** On another laptop or desktop, click
**Make this computer the hub**.

1. It waits for your other computers to call, and lists those it has
   *not heard from*. If one of these removed a computer lately, that
   computer could get back in. Wait for them, or go on.
2. Paste or type your recovery sheet, or only its code, and click
   **Next**. That shows your other computers that it is you. If something
   in the network looks odd, as a computer removed lately, kakel asks
   **Who stays in Home?** first. Your computers are ticked; one that was
   removed is not. Leave it unticked if it was lost or stolen. Where two
   rows have one name, as a laptop stolen and joined again, each says
   whether it is the one in the network now or the one removed.
3. The code is used up, and you get a **new recovery sheet**. Put it on
   paper, and destroy the old one. Somebody with an old sheet could fool
   a computer that has been away since before you replaced it.
4. If the old hub was stolen, or won't come back, click **Remove …
   from the network…** there.
5. Your phones need new codes: the old hub's key went with it. Choose
   **Show the codes again…** from each phone's menu.

**The new hub is in another place**, as when the hub at home was stolen,
and the office computer takes its place. The public name it keeps, as
`robin-home.example.net`, leads to the router at home, where the hub is no
more. So **Make this computer the hub** looks the name up, and asks for the
address the router here shows for the internet, if kakel doesn't know it.
Where the two differ, the page says so before you go on, and again beside
the new sheet. Then do one of these:

- Turn the name on in the router here (DDNS), and off in the one at home.
  Your computers find the hub by themselves. If the hub at home was stolen,
  you can't turn it off there, and the thief's router or computer may move
  the name back: change the password of your dynamic DNS account, and give
  the new one to the router here. Until then, the hub's row on your other
  computers says that the name leads to another hub, the old one.
- Give this place's own name: **Change router and address…** under The
  hub. Computers that meet the new hub learn it. Those away, which still
  look at home, Settings › Network lists, with what to do on each. On a
  laptop or desktop, type the new name as **The hub's new address** under
  Every hub, in order (behind its link while the old hub answers), and
  click **Connect**, or bring it to the new hub's
  place once. On a server, type

      kakel -serve -install -hub-at robin-office.example.net

  Its other options stay as they were. Or remove it, and join it again
  with a new invite.

**I don't have the sheet** goes on without it. That works only when no other
hub of the network runs, as one of those takes a new hub only with
the sheet. Then your other computers
can't tell that it is you. Each laptop and desktop asks *Did you do
this?*, about a minute after it finds the new hub. Say Yes there. On each
server, run

    kakel -network-accept-hub

It shows the new hub and asks for yes or no. Until then that computer
can't reach the new hub. If you did not do this, say No: somebody may
have one of your computers. The computer then keeps to the old hub. You
can still change a No on the same page, or with the same command.

A computer that was off finds the new hub when it starts. At home it
finds it by a search on the LAN, with no change on the router. If it
can't read the old hub, and the sheet was used, it may first try for an
hour. That is an hour with kakel running: a restart doesn't start it
anew.

**An old hub that wakes up** looks for a newer network before it serves.
Your other computers also tell it. When it learns that another took its
place, it stops, says so, and sets its hub folder aside. On a server,
start `kakel -serve` without `-hub` from then on.

**Removing the hub's computer.** Remove from network… on its card offers
to give the network another hub first.

**Taking one of several hubs off.** Click **Remove** on its row under
Every hub, in order. A hub that runs says yes itself, and nobody is asked anything. A
dead one can't: the question then shows a field for your recovery sheet,
and you get a new sheet. It can't be done without the sheet, so that nobody
does it with a computer of yours they took.

**You hear of every change.** Each of your other laptops and desktops shows
a notice, with which computer signed it, when:

- a computer is let in, removed, or gets new keys;
- the phones are taken off, or get new codes;
- a hub is added, taken off, moved, replaced, or gets another
  address or port;
- an admin key is added that belongs to none of your computers.

The Window Log keeps them all. Many changes at once become one notice. If
that wasn't you, remove that computer from the network.

**The hub says itself how it is reached.** Your other computers and a hub
refuse a change of its port, names or key for phones that the hub didn't say
yes to, unless your recovery sheet signed it. If the network is wrong about it
all the same, the computer that runs the hub puts it right by itself, and says
so in a notice. If its secrets are locked, it asks you to unlock them first.

**A stolen laptop is yours until you remove it.** If it is on, and its
secrets open, it can do what you can. With **Everything** on, it can also
work on your other computers as you, and so have a hub there say yes.
Remove it from the network at once, from any other laptop or desktop. Until
then it can disturb the network: remove a computer, take the phones off, or
fill a hub. You are told of each, and your recovery sheet puts it right.

**Remove from network…** removes that computer. If it let others in, they are
listed at the top, and none is ticked: your old laptop may have let in every
other one. Tick those you don't know. A hub, or a computer that runs one,
goes only with your recovery sheet, so ticking one asks for that.

**Your recovery sheet always removes it**, at the first try, while one hub
answers. If the admin key alone doesn't do it, the same question shows a
field for the sheet within half a minute, and under it everything in your
network:

- Ticked stays, and the rest is removed. After it, your network is exactly
  that list.
- *Look at these first* has what the removed computer let in, and any admin
  key that belongs to none of your computers. Untick what isn't yours. If two
  laptops were stolen, untick the other one too: one use of the sheet
  removes both.
- *Not in the network now* has those that were removed lately. Tick one to
  put it back. One that heard of its removal has deleted its keys, so it says
  that it needs a new invite.
- An address that your phones open has a row too, with the computer it goes
  to. If somebody changed it, the row says who, and another row puts it back
  as it was.
- Settings that this version of kakel doesn't know are left out, and the
  list says so when there are any.

Your other computers follow the sheet at once, also when somebody changes the
network at the same moment. Whatever somebody does while you read the list
isn't in it. If that was one of your own computers, kakel says afterwards what
to do again. A computer that came in meanwhile is out, says so, and can join
again with a new invite. If you use the sheet on two computers at once, the
second says that the sheet was used, and shows the list again: the new sheet
works there.

**Your network went two ways.** Two computers may change the network
while neither hears of the other, as when each becomes the hub. Neither
change can win by itself, so some computers follow the one and some the
other. Settings › Network then says so, with what the other side removed
or let in. On a computer of the side you want to keep, paste your
recovery sheet and click **Keep this computer's side**. kakel shows who
stays, as when the sheet removes a computer: what the other side changed is
marked. Untick what isn't yours, or was stolen, and click **Settle it**. The
other side follows, and you get a new sheet. If the sheet was already used on
one side after they parted, that side wins by itself. Only if it was used on
both can it settle nothing. Then have each computer of the other side leave
the network, with **Leave…** in Settings › Network, and join again with a new
invite.

A computer running an older kakel can't check who named a new hub.
Update your computers before you move or replace the hub. A network hub
that runs v0.12.2-beta.31 or older loses the old hub's yes. Your computers
wait a minute for it to come another way before they ask. If one still asks
*Did you do this?* after a move of yours, say Yes there.

## Your first network

This part takes you from nothing to all your computers in one network,
step by step. You need to be able to install a program, and you need
your router's password. You need to know nothing about networks.

It follows Robin, who has:

- a Windows desktop at home, which stays on,
- a Windows laptop,
- a Linux computer at the office,
- a small Linux computer in a cabin, with no screen,
- a phone.

When it is done, Robin opens a terminal or the files of any of them
from any other, wherever they are, and has the same passwords, notes
and SSH keys on the laptop, the desktop and the office computer.

This needs a kakel newer than v0.12.2-beta.32.

A few words first:

- **The network** is your own computers, and only those. Each of them
  runs kakel. It costs nothing and needs no account.
- **The hub** is the computer where the others meet. Pick one that stays
  on: Robin's desktop.
- **The router** is the box that brings the internet into your home. It
  has a page of settings, behind a password, often written on its back.

### 1. Install kakel

**On Windows.** On the [releases
page](https://github.com/marrasen/kakel/releases), download the zip for
Windows, as `kakel_v0.13.0_windows_amd64.zip`. Right-click it, choose
**Extract All…**, and open `kakel.exe` in the folder it makes.

Windows doesn't know kakel's publisher, so it shows a blue window:
**Windows protected your PC**. Click **More info**: it shows *Publisher:
Unknown publisher*. Then click **Run anyway**.

kakel's installer opens: **Install kakel**. Tick what you want. On the
computer that is to be the hub, tick **Start kakel with the computer, in
the tray**, so the hub runs after a restart. **Keep kakel up to date**
installs new releases by themselves. Click **Install**, then **Open
kakel**.

kakel opens a window with a terminal. Its settings are in the ☰ menu at
the top left, under File › Settings, or press Ctrl+,.

Where the rest of this guide sends you:

- **Settings › Network**: ☰ › File › Settings, then the tab Network, the
  last one. In a small window, the tabs scroll: drag them sideways, or
  make the window wider.
- **Machines**: ☰ › View › Machines, or Ctrl+Shift+B. It has a card for
  each of your computers, under Your computers.
- **Secrets**: ☰ › Secrets › Show Secrets.
- **The launcher**: Ctrl+Alt+K, from any program. Type a computer's
  name, and press Enter to open a window on it. **All Commands…**
  (Ctrl+Shift+K, or ☰ › Help) finds them the same way.

**On Linux with a screen**, do the same with the file for Linux, as
`kakel_v0.13.0_linux_amd64.tar.gz`: unpack it and open `kakel`. Or type
this in a terminal, which fetches the newest kakel and installs it:

    curl -fsSL https://raw.githubusercontent.com/marrasen/kakel/main/install.sh | sh

**On a computer with no screen**, as the cabin's, use that same line
over SSH, a way to type commands on another computer. Wait with the
rest until step 6.

More: [Install](README.md#install).

### 2. Create the network

On the desktop, open Settings › Network, and click **Create a network**.
kakel asks one thing per page:

1. **Name of the network.** Leave it as Home, and click **Next**.
2. **Where do your computers meet?** Choose **This computer**, and
   leave both boxes ticked: **Start kakel when I sign in** and **Keep
   this computer awake**. Click **Next**.
3. **The router.** Your other computers reach this one from outside
   only if your router lets them in. You open one port, a numbered door,
   that leads to this computer. See [step 3](#3-open-a-port-in-the-router).
4. **Your home's name on the internet.** See [step
   4](#4-a-name-for-your-home).
5. **Passphrase for your secrets.** Secrets is where kakel keeps your
   passwords, locked with this passphrase. Type it twice. Nobody can
   reset it: write it down. Each computer asks for one of its own when
   it joins: it may be the same as this one, or another.
6. **What does this computer share?** Leave **Let my other computers
   use this one** ticked, and click **Create**.

Windows now asks whether kakel may use the network. Click **Allow**, or
**Allow access** in older versions of Windows; if there is a box for
**Private networks**, tick it. Without that, your other computers can't
reach the hub.

7. **Your recovery sheet.** It is your way back in if your laptops and
   desktops are all lost. Print it or write it down, and keep the paper away from your
   computers. **Copy** puts it on the clipboard, **Save as a file…**
   writes it to a file. If no window opens to ask where, kakel puts the
   file in your home folder and says so: move it to a USB stick or
   another computer. Tick **I have it on paper**, and click **Next**.

The last page says **Home is ready**.

### 3. Open a port in the router

On page 3, click **Open the router's page**, and sign in with the
router's password.

1. Find the address the router shows for the internet. It may be on its
   first page, or under Status, WAN or Internet, as `203.0.113.10`. Type
   it into kakel. kakel says *This is a public address, so a port forward
   can work.* If it says something else, see [What your router's address
   means](#create-a-network).
2. Find **port forwarding** in the router. It may be called NAT,
   virtual server or port mapping. Add one with what kakel shows: the
   protocol **UDP**, the port from outside, the computer it goes to (this
   one), and the port there. Each value has a **Copy** button. Save it in
   the router.
3. While you are there, give this computer a fixed address, if the
   router can: often called a DHCP reservation. Otherwise the router may
   give it another address one day, and the forward leads nowhere.

Click **Next** in kakel. **Skip** makes a network that works at home
only: you can do this later, with **Change router and address…** in
Settings › Network. The recovery sheet holds the hub's address, so make
a new one after that: **Make a new sheet…** under Recovery sheet, and
destroy the old.

### 4. A name for your home

Your provider may change your home's address. A name that follows it,
as `robin-home.example.net`, lets your computers find home all the
same. Many routers give one for free: look for DDNS or Dynamic DNS on
the router's page. Type the name into kakel. It says whether the name
leads to your router's address.

No name? Tick **I have no name, use the address …**. It works until
your provider changes the address. You can add a name later. More: [A
name for your home](#a-name-for-your-home).

### 5. Add the laptop

At home, install kakel on the laptop, as in step 1.

1. On the desktop, in Settings › Network, click **Add a computer…**.
   Leave **Laptop or desktop** chosen, and click **Copy**. That copies an
   invite: a line of text that lets one computer in, for 15 minutes.
2. Get the line to the laptop: mail it to yourself, or put it in a note
   you open on both.
3. On the laptop, open Settings › Network, and click **Join a network**.
   Paste the line under **Invite**. Type a passphrase for the laptop's
   secrets twice, and click **Join**.
4. The laptop shows **four words**. The desktop asks **Let robin-laptop
   in?**, with three sets of words. Click the set that the laptop shows.
   If none of them is the same, click **None of these**: somebody may be
   in between.

The laptop says **This computer is in Home**. On Windows, it then asks
**Let your computers at home reach this one directly?**: click
**Continue**, and then **Allow** or **Allow access** in Windows' own
question.

More: [Add a computer](#add-a-computer) and [The four
words](#the-four-words).

### 6. Add the office computer, and the cabin

Take the laptop along: it can make invites too.

**The office computer.** Install kakel there, as in step 1. On the
laptop, click **Add a computer…**, copy the invite, and join on the
office computer as in step 5. This also shows that the port in your
router works: the desktop then says *Reached from outside:
robin-office*.

**The cabin.** On the laptop, click **Add a computer…**, choose
**Server**, and copy the invite. Over SSH on the cabin's computer, after
installing kakel as in step 1, type:

    kakel -serve -install -network-join '<the line>'

If it says *kakel: command not found*, type `~/.local/bin/kakel`
instead of `kakel`, or sign in again. It prints four words: pick them
on the laptop. Then it says *Home let this computer in*, and starts
kakel as a service, which goes on running when you close SSH. If the
service would stop when you log out, it says so before the four words,
as something to do once the cabin is in, and again after *Started it*:
type the line it shows once, then or in another terminal, to keep it
running and have it start again after the cabin's computer restarts,
also when nobody signs in:

    sudo loginctl enable-linger "$USER"

If SSH closes while it waits for the words, the join goes on: pick the
words on the laptop all the same. Ctrl+C cancels the join, and the
invite with it: make a new one on the laptop for the next try.

More: [Running kakel on a server](#running-kakel-on-a-server).

### 7. Add the phone

The phone needs no kakel, only the WireGuard app. On the desktop,
click **Add a phone…** in Settings › Network, and follow [Add a
phone](#add-a-phone).

### 8. The same passwords everywhere

In Settings › Network, turn on **Keep passwords, notes and SSH keys
the same on my laptops and desktops**. Then turn it on on each of the
others. A computer that has them asks **Give robin-laptop your
secrets?**: click **Allow** if it is yours. With more computers, more
than one may ask at once. Answer one: the others' questions then close
by themselves, and a line there says whether it was let in or refused, once
that has reached them. Servers carry them locked, and can't read them. More: [Passwords, notes and SSH keys on all your laptops and
desktops](#passwords-notes-and-ssh-keys-on-all-your-laptops-and-desktops).

### 9. See that it works

- Settings › Network lists **Your computers**, each with a dot. It is green
  while that computer is on and reached. A computer switched off may
  still show green for up to half a minute.
- **Open Window** opens a window on another of your computers, with
  its terminal. It is the first button on the computer's card in
  Machines, under Your computers, and in the ⋯ menu beside it in Settings ›
  Network. The launcher (Ctrl+Alt+K) has it too: type the computer's
  name.
- That window is a window of the other computer's kakel. While no
  window of kakel is open on that computer, as when kakel is only in the
  tray there, it stays off that computer's screen. A window that is
  minimised, or on another virtual desktop, counts as open; another
  program's windows don't count. A notice there says only
  *robin-laptop opened a window here*, and so does the Window Log.
  There, **Show Hidden window from robin-laptop** in the menu of kakel's
  icon in the tray shows it, and so do its rows in Machines, which say
  only *Hidden pane*. What its programs copy stays on the laptop, and an
  agent's question in it is sent back to the agent, as nobody there can
  answer it. It stays open when the laptop goes away, to come back to,
  and Quit kakel asks about it as about any window. Its terminals end
  when kakel there ends, as all of kakel's do on a laptop or desktop.
  kakel there starts again in the tray, after an update or with the
  computer, so what the laptop opens again stays hidden, unless a
  layout set to open at start opens a window there: then it opens in
  that window. With no tray there, or with the tray gone for more than
  20 seconds, it shows. With
  a window of kakel open there, it opens in that window, as a terminal
  opened there would, and whoever sits at that computer sees what you
  type, as you type it.
- From outside: turn on the phone's hotspot, connect the laptop to it,
  and open kakel. The desktop then says *Reached from outside:
  robin-laptop*, with the time. Until somebody came in from outside, it
  says *Nobody has come in from outside yet*. More: [Away from
  home](#away-from-home).

### When something goes wrong

- **A computer can't join from outside.** On the desktop, open **It
  didn't work** in Settings › Network, and check what it lists. See
  [When a join doesn't get through](#when-a-join-doesnt-get-through).
- **Windows keeps the others out.** Settings › Network says so, and
  **Open Windows settings** opens the place to change it.
- **The hub's computer dies.** On the laptop, Settings › Network says
  *robin-desktop is the hub, and can't be reached now*. Click **Make this
  computer the hub**, and type your recovery sheet. Move the port forward in the
  router to the laptop. See [Another computer as the
  hub](#another-computer-as-the-hub).
- **A laptop is stolen.** On another computer, choose **Remove from
  network…** in the stolen one's ⋯ menu, under Your computers. Then change
  the passwords it had: kakel lists those it could read. If the stolen
  laptop was the hub and is still on, The hub offers **Move the hub
  here…** instead, and so does Remove from network…: move it, then remove
  the stolen one. That needs no sheet. If it goes off halfway, kakel goes on
  trying, and **Make this computer the hub** comes once it doesn't answer.
  If the stolen hub is off, click **Make this computer the hub** on another
  laptop or desktop, as when the hub dies, and then **Remove robin-laptop
  from the network…** beside the new recovery sheet. If that computer is in
  another place, as the office, see [Another computer as the
  hub](#another-computer-as-the-hub). See [Remove, replace and
  recover](#remove-replace-and-recover).
- **Every laptop and desktop is lost.** Your recovery sheet brings the
  network back, with the help of a computer that is left, as the one in the
  cabin, or of a backup file. The sheet alone can't. If you have no server,
  make that file now: **Save a backup…** under Recovery sheet in Settings ›
  Network. See [Everything is lost](#everything-is-lost).

## Your kakel network

Your computers can form a network of their own: a laptop, a desktop and a
`kakel -serve` at home each see the others and open windows on them,
with no Tailscale and no codes. A signed list, the roster, says which
kakels are yours. Only a laptop or desktop holding the network's admin
key can change it. Each kakel signs in with its own device key, so no
key is copied between them unless you carry one (see Keys while your
laptops are closed).

### Create a network

On the first computer, open Settings › Network › **Create a network**. One
page at a time asks what it needs. **Back** keeps what you typed, and if you
close kakel on the way, Create a network goes on where you were. The network
is made once, when you click **Create** in step 6. Nothing is made before that.

1. **Name.** What the network is called, as Home.
2. **Hub.** Where your computers meet. One of them is the hub, and the others
   find each other through it. Pick one that stays on.
   - **This computer**: kakel runs the hub here, also while its window is
     closed. Leave **Start kakel when I sign in** and **Keep this computer
     awake** ticked. Only an installed kakel can start when you sign in.
   - **Another computer of mine**: one without a screen, or one you are not
     at. Type its name on the internet first, as `home.example.net`: the
     page puts it in the command as `-hub-name`. Without it, your other
     computers find the hub only while they are at the same place as it.
     Run the command there, with another port after `-hub` if you like, and
     paste the line it prints. If you ran it without the name, type the
     name on the page anyway: it is kept for the hub all the same. See
     [The hub on a server](#the-hub-on-a-server). For an older `kakel
     -relay`, paste its `kakel-claim` line there, or open **My hub there is
     an older kakel -relay** and type its address, its fingerprint and the claim
     token it printed.
   - **Later**: your computers reach each other at home only, while this
     one is on.
3. **Router.** Your computers get in from outside only through your router.
   Type the address it shows for the internet: kakel says whether a port
   forward can work with it. Then add the port forward with the values shown,
   each with **Copy**. **Skip** makes a network that works at home only.
   When the hub is another computer and has a name, your computers use that
   name, and the address is only a check. The page says where the name leads:
   if your router shows the same address, click **My router shows …**. **Skip**
   leaves out the check, and the hub keeps its name.
4. **Address.** Your home's name on the internet. kakel looks it up, and says
   whether it leads to the address your router shows. See [A name for your
   home](#a-name-for-your-home).
5. **Passphrase.** For your secrets, a locked store on this computer. It
   keeps your passwords, and the key that adds and removes computers. This
   step is left out when you have secrets already.
6. **Share.** Whether your other computers may use this one, and which of your
   saved machines they get. Sharing sends none of your passwords or key files:
   those reach your other laptops and desktops only if you sync them in Secrets.
   With Everything on already your other computers can use this one, and the
   step says so: turn it off in the Sharing pane if they shouldn't.
   Click **Create**.
7. **Recovery.** Your recovery sheet. Put it on paper, tick **I have it on
   paper**, and keep it away from your computers. It is your way back in if
   every laptop and desktop of yours is lost: see
   [Everything is lost](#everything-is-lost). If you close kakel here, it
   says so when it starts, and **Show the Sheet** opens the sheet again.

The last page says how the network stands, and adds your next computer or
phone.

**kakel can't open your network.** When kakel can't read the network this
computer is in, as with a locked system keyring, Settings › Network says so and
why. It leaves everything as it is.

- **The keyring may only be locked.** Unlock it, or sign out and in again, and
  click **Try again**: kakel needs no restart.
- **The keys are gone for good, or files are damaged**, as with a new keyring or
  a folder copied from another computer. **Try again** can't help then. Click
  **Set aside…**: kakel asks first, and then moves the network's folder, and
  the hub's if this computer was the hub, into a folder called
  `network-aside-` with the date and time. Nothing is deleted. After that you
  can create, join or recover a network here.

What you lose here is this computer's place in the network, and changes that it
hadn't sent yet. If it was the hub, your other computers can't meet from
different places until there is a hub again. They keep the network. Let one of
them add this computer again, or recover the network here with your recovery
sheet: see [Everything is lost](#everything-is-lost). If this was the network's
only computer, the sheet can't bring it back without a backup file.

A recovery that you signed, and that kakel can't go on with, is said on the same
page: *A recovery that you signed waits on this computer*. **Try again** and
**Set aside…** are there too. Its folder has your new recovery sheet, the only
one, so set it aside only when its keys are gone for good. Until it is done or
set aside, kakel creates and joins no network.

**To put it back**, if the keys come back after all:

1. If you have created, joined or recovered a network here since, leave that one
   first, if you can do without it: a computer is in one network at a time.
2. Close kakel. Open the folder `network-aside-…`: the question and the notice
   after it said where it is, and kakel's log says so too.
3. In it are `network` and, if this computer was the hub, `hub`. Delete the
   folder `network` beside `network-aside-…` if it is empty, and move both into
   its place. If a `hub` or a `network` with something in it is there, move
   that one away first.
4. Start kakel.

**What your router's address means.**

| kakel says | What to do |
|---|---|
| a public address | Add the port forward. |
| a private address | Your router is behind another router. Add the same port forward in that one too, leading to this router. |
| your provider shares one address (CGNAT) | No port forward can work. Ask your provider for a public IPv4 address of your own, or put the hub in another place. |
| an IPv6 address | Many networks away from home can't reach it. Look for an IPv4 address too. |
| not an address on the internet | Check that the router is connected to the internet. |

You can go on with any of these. The Network page says later what is wrong.

**The port is taken.** If another program uses the hub's port when you click
Create, kakel says so and makes nothing. Close that program, or click **Use
another port** and change the port forward too.

### Away from home

Under the network's name, Settings › Network says how the hub on this computer
stands:

- **Works at home only**: you skipped the router. Click **Set up away from
  home…** to do it now.
- **Nobody has come in from outside yet**: kakel can't test the port forward
  from inside the network the hub is on. Turn on your phone's hotspot, connect a laptop of
  your network to it, and open kakel there.
- **Reached from outside**, with who came in and when: the port forward works.
- **Reached from outside over IPv6 only**: somebody came in, but IPv6 doesn't
  need the port forward, so kakel doesn't know yet whether the forward works.
  Until it does, computers and phones on networks without IPv6 may not reach
  the hub.
- **The hub runs, but Windows keeps the others out**: the lines under it say
  why, and **Open Windows settings** opens the place to change it.
- **The hub is off.**

Your other computers say *Reached from outside* too, as soon as the hub has told
them, and go on saying it after a restart. That takes this version of kakel on
both. With an older one at either end, they say whether they reach the hub, as
before. A server isn't told which phone came in.

Only a hub in kakel tells them. An older hub, started with `kakel -relay`,
doesn't say who came in from outside.

If the laptop can't get in, open **It didn't work** and check:

1. The forward in the router is for UDP, not TCP, and both ports are the
   hub's.
2. It leads to the hub's address now. Give the computer a fixed address in the
   router, often called a DHCP reservation.
3. The phone is on mobile data, with its Wi-Fi off.
4. Some networks block UDP. Try once from another place.

A computer at home that gets in by the home's own address doesn't count, as far
as kakel knows that address.

kakel also says there when your home's name doesn't lead to the address your
router showed, or the one your computers last came in at. **Change router and
address…** is always there on the computer that is the hub, and changes them. A
computer that is away while your home's name changes finds the hub again once it
has been at home. Phones need their codes again: choose **Show the codes
again…** from each one's menu.

### A name for your home

Your internet provider may change your home's address at any time. A name that
follows it, often called DDNS or dynamic DNS, lets your computers find home all
the same.

1. Open your router's page and look for DDNS, Dynamic DNS or the maker's own
   name for it. Many routers offer a free name there. Turn it on and choose a
   name.
2. If your router has none, use a DDNS service. The router, or a small program
   on a computer that stays on, tells the service when the address changes.
3. If you have a domain of your own, its provider may offer DDNS too.

Type the whole name in the step Address, as `home.example.com`. A new name can
take some minutes to work. A name with letters such as å, ä or ö works too. A
private address, as `192.168.1.5`, works at home only, and kakel says so.

With a public address and no name, tick **I have no name, use the address …**.
When your provider changes the address, computers elsewhere can't find home until
they have been there once. You can give a name later, with **Change router and
address…**, or **Set up away from home…** when you skipped the router.

### Add a computer

On a laptop or desktop in the network, Settings › Network › **Add a
computer…** makes an invite. It sits at the top of the page, under Your
computers. Only a laptop or desktop holding the network's admin key makes
invites. Pick **Laptop or desktop** or **Server**: each pick makes a new
invite. An invite lets one kakel in, within 15 minutes. The page shows
it as a `kakel://network` link, with **Copy**, and as a QR code of the
same link, for a phone camera or another screen. Inside the link, after
`invite=`, is the invite's one line of text, starting `kakelnet2.` (or
`kakelnet1.`, for a network that older kakels can reach too). That line
alone works wherever the link works.

Then, on the new computer:

- **On a laptop or desktop**: Settings › Network › **Join a network**. All it
  needs is on one page:
  1. **The invite.** Paste the line. The page says whose network it is for, and
     until when it is good.
  2. **A passphrase for your secrets**, typed twice. It is left out where this
     computer has its secrets already.
  3. **What does this computer share?** As when you [create a
     network](#create-a-network): your other computers may use this one, and get
     the machines saved here. Both are ticked, and you can untick them before
     you click **Join**. Nothing is shared before this computer is let in.
- **On a server**: `kakel -serve -install -network-join '<the line>'`, with an
  invite for a **Server**. It prints four words and waits. Once it is let in, it
  says so, and goes on to run kakel as a service (see [As a systemd
  service](#as-a-systemd-service)), also if your SSH connection ended meanwhile.
  Without `-install` it waits the same way, and then serves. A server in a
  network needs no `-relay` and no `-port`: your computers reach it through the
  network's hubs, and directly at home.

These open the same page with the invite filled in, for you to click **Join**:
the invite pasted into the launcher (**Join Home**, or **Join Network** for a
bare `kakelnet2.` line, which carries no name), `kakel -network-join '<the
invite>'`, and the `kakel://network` link, where the system opens such links
with kakel. A web page can hand kakel a link, so the page says that the invite
came from outside: join only a network of your own.

#### The four words

The computer that joins shows **four words**, as *anchor lemon quiet stone*. The
one that made the invite asks **Let robin-laptop in?**, with three sets of words.
Click the set that the other computer shows: all four words must match. Then it
is in, and has a card under **Your computers** in Machines on every kakel. Its dot is
green while it is online. It goes grey at once when kakel there quits or the
computer shuts down, and within 25 seconds when it is cut off, asleep or
loses power: its next beat to the hub doesn't come. The hub's own line goes
the same way when the hub stops answering.
**Open Window** on the card opens a window on it: no code and no fingerprint.

If none of the three is right, choose **None of these**. Enter and Escape do
that too. Nobody is let in, and the invite is closed, also when you click a wrong
set. Somebody may be in between the two computers, so make a new invite and send
it another way, as by phone.

The words are made on both computers, from the whole invite and from all that the
new computer sends: its keys and its name. Whoever swaps any of that on the way
makes the two screens show different words. How you paste the invite makes no
difference, also where mail broke its line in two. They can't look for keys that
happen to give the same words either: each try is slow on purpose, and they have
until the invite runs out. The fingerprint of the new computer's key is under
**Device key** on its page.

A kakel of v0.12.2-beta.32 or older doesn't know the words. Then both computers
show the fingerprint of the new computer's **device key** instead. Let it in only
if the two are the same. If one of them shows four words and the other a
fingerprint, refuse, or choose **None of these**: somebody may be in between.

**The fingerprint guards less than the words.** It is the new computer's key alone,
and says nothing of the invite. If one of the two computers has beta.32 or older,
somebody who can change the invite on its way can put their own hub in it, and
both computers still show the same fingerprint. So update both first. If you can't,
send the invite a way that nobody else can change, as on a USB stick.

**The words guard the network that the invite is for.** They can't stop somebody who
gives the new computer an invite to a network of their own, and lets it in there.
So if the new computer says it is in, and you picked no words, choose **Leave…** on
it at once, and on a server type `kakel -network-leave`.

**On a laptop or desktop that comes too late for what you ticked.** It shares that
the moment it is let in: the machines saved on it, and the use of the computer itself.
In a network of somebody else's, they have it before you can read the advice to
leave. So join only with an invite that you made yourself, and got in a way you
trust. Not sure of the invite? Untick both, and share them once your own computer has asked
you for the words.

#### A server leaves its network

Type this on the server:

    kakel -network-leave

It says what it deletes, and does it when you type *yes*: kakel's copy of the network
and its keys, and the hub's folder with the hub's keys if the server has one. A
join that still waits is cancelled, with no question. It works while kakel runs there,
as a service too: that one closes the windows your other computers have open on it,
and goes on without the network. Your other computers still list the server, so remove it
there too. Your files and the service itself stay.

To go to another network, leave first. `-network-join` with an invite to another
network than the one the server is in stops with an error that names both. After
that, `kakel -serve -install -network-join '<the line>'` joins the new one. If the
server is to be in none, stop the service: `systemctl --user disable --now kakel`.

On a laptop or desktop, leave in Settings › Network instead: its admin key is in your
secrets, and goes too.

#### When a join doesn't get through

What you picked stays on the page while kakel is open, so you can click **Join**
again later, also from another network. An invite is good for 15 minutes: after
that, make a new one.

- **Home didn't answer.** The hub is off, its port isn't forwarded, or the
  network you are on blocks UDP. Try once on your phone's hotspot: if that works,
  your network blocks UDP.
- **The invite works only where the hub is.** The hub has no name or address on
  the internet yet. Join at home, or choose **Set up away from home…** on the
  hub's computer and make a new invite.
- **Used already**, **closed**, or **ran out**: make a new invite. If it was
  used and it wasn't you, choose **None of these** where it asks.
- **Home did not let this computer in**: somebody chose no there, or a wrong set
  of words.

**Cancel** takes the join back, also on the other computer, and leaves nothing of
it here. If the hub doesn't answer just then, kakel goes on trying to tell it for 20
seconds, while you go on with something else, and says so if nobody was told. If you close kakel while it waits, it goes on waiting with the same
words when you open it again. So does the computer that made the invite: it shows
the invite again, or asks **Let robin-laptop in?** again, until you answered or the
invite ran out. If nobody lets the new computer in before that, it gives up by
itself and says so.

On a server, Ctrl+C cancels the join of `kakel -serve -install -network-join`.
Without `-install` it only stops kakel: run `kakel -serve` before the invite runs
out, and it waits on with the same words. With a new invite, the new join takes the
place of the one that waits: the command that still waits for that, as after a lost SSH
connection, says so and ends, and leaves the new one alone. A bad invite in `-network-join` changes
nothing: the join that waits goes on waiting.

An invite works once. A kakel already in a network can't join another, and says
so.

A portable copy keeps its files beside the program, so it joins as a
kakel of its own, beside the kakel installed on the same computer. Its
name ends in "(portable)".

### Kakels you saved before

A kakel you saved before the network, by an address or through a relay
with a code, moves to its card once it joins. Your kakel finds it by its host key,
never by name, and asks once: **Move these kakels into your network?**
Each one ticked keeps its name, its folder and its kept tunnels, and
leaves the saved list. One connected now is connected again through the
network, with its tabs. Nothing moves without the yes, and the Window
Log says what moved. Not Now leaves it saved, and kakel asks again when
it next starts.

A portable copy carries the host key of the kakel it was made from.
When two of your computers give one host key, the code you saved it with
tells them apart. When nothing does, kakel leaves the saved kakel as it is, and
says so in the Window Log.

### The network's hubs

The roster lists the network's hubs, in order, each with the
fingerprint of its certificate. The network gives each kakel their
addresses and fingerprints, so there is nothing to type on the kakels
that join. Your computers try the hubs in that order: with the first
one down, they meet at the next. Through a hub, a file copy runs on a
connection of its own, so it doesn't queue behind typing.

Settings › Network › **Every hub, in order** lists them, each with a dot that is
lit while this kakel is connected there, its fingerprint, and how this
kakel's copy of the config stands against it. Only a laptop or desktop
holding the network's admin key changes the list:

- **Add a hub…** opens a form for a hub's `kakelhub1.` line: see [The
  hub on a server](#the-hub-on-a-server). Pasted, the fields for the
  fingerprint and the token fold away. For a hub, type its address
  instead, as `picard.example.net:7443`, the fingerprint it printed,
  and its claim token. Start the hub first, as in [Setting up your
  network hubs](#setting-up-your-network-hubs). A new hub
  goes last in the order, and there is no way to move it up. A hub
  that belonged to this network before takes it back with no token.
- **Replace certificate…** on a hub's row has that hub make a new
  certificate, and signs its fingerprint into the roster in place of
  the old. Your computers follow with no question. The old certificate
  keeps answering until every kakel has moved, or a week has passed.
- **Remove** on a hub's row takes it off the roster, after asking.
  Your computers stop using it. The hub keeps what it holds until you
  wipe it. The network keeps one hub at least, so the last one can't
  be removed.

The Sharing pane lists the network's hubs under Set up › Relays,
named after the network, as "Home (your computers only)", with nothing to
pick or remove there. Only your computers reach them. Shares and links
never use them.

### Direct at home

On a home network your computers reach each other without the hub.
kakel then listens on that network for your computers alone, while
Everything is on. A kakel card's chip says "direct" or the hub's
name, with the time a round trip takes. Once a network is home, your
computers on it reach each other even with the hubs down or the internet
out. On Windows, kakel explains the firewall question before it comes.

kakel takes a network as home in one of three ways:

- **By itself**, when it reaches the hub there at a private address.
  The hub tells your computers its own LAN addresses, so this works when
  the roster names it by a public name, as `home.example.net:7443`,
  too. kakel tries the hub at each of those addresses that lies in a
  network it is on, and checks the hub's fingerprint. A café with
  the same addresses makes nothing home: the fingerprint decides. This
  needs a hub from this release or newer.
- **In Settings › Network › Direct at home**, with the switch **This
  network is home**. Never mark a café's network as home.
- **On a server**, with `kakel -serve -home`. It takes each network the
  server is on as home. A start without `-home` takes away the marks
  `-home` made. Marks made in Settings stay, and `-home` leaves a
  network that Settings marked as not home as it is.

Only private addresses count. A network is told apart from others by
its prefix and its gateway, so a computer with no gateway kakel knows
can't have a home network.

Direct at home is built on Linux and Windows. On macOS it isn't yet:
kakel there can't read the gateway, so your computers reach a Mac through
the hub. Settings › Network says so.

### Shared machines

A machine saved on one kakel stays on that kakel until you share it.
**Share with your computers** in its gear shares it with every kakel of
the network:

- its name, address, port, user, its Via, its terminal type, and whether
  Shell Setup is on;
- its folder and its profiles;
- where its files open, and its locations in their order;
- its host keys. kakel takes the keys `~/.ssh/known_hosts` holds for the
  machine at share time, so another kakel opens it with no host key
  question. known_hosts is only read, never written.

Key files, passwords and the shell a new terminal there runs stay on
each kakel. Only a laptop or desktop changes a shared machine's
profiles, files default and locations. **Keep on this computer only**
takes it back to this kakel. Creating or joining a network offers to
share your saved machines, and to merge one the network shares already.

A machine you use now can't be shared yet: it gets a new ID as it is shared,
and its open connection goes by the old one. kakel says so, and shares it by
itself once you disconnect it in Machines and close what is open on it, also
after a restart. The others are shared at once. Its gear says **Don't share it
once disconnected** until then, to change your mind. If a share fails, choose
**Share with your computers** in the gear to try again.

A host key that changes on a shared machine fails everywhere, as it
would on one kakel.

### Machines of one kakel

A kakel can show a machine it has saved to your other computers, as a NAS
only a server at home reaches. Turn on **Show to your computers** in the
machine's gear. Your other computers list it under that kakel's card, and
reach it through that kakel, with SSH from end to end: each signs in
with its own keys. Only a machine the kakel reaches itself can be
shown: not one behind a Via, a window or a code. On your other computers
its gear says *Edit on \<kakel\>*: a click opens a window on the kakel
that shows it.

On a server, name the machines to `kakel -serve`, comma separated:

    kakel -serve -show nas,marcus@backup.lan

Saved machines go by name. An address, as `[user@]host[:port]`, is saved
first if no saved machine has it. A name that is neither a saved
machine nor an address, as a typo, is said in the log and saves
nothing. Given or not, `-show` is the whole list: a machine it no
longer names stops being shown, and a server started without `-show`
shows none.

A machine a removed kakel showed or shared stands grey on your computers,
under Left by a removed kakel. On a laptop or desktop, its ⋯ menu has
**Take Over** and **Delete**.

### Signing in to your machines from another computer

Sharing a machine shares where it is and who you sign in as. kakel changes
nothing on the machine, and never connects to it by itself for this. To sign
in from another of your computers, share what you sign in with:

- **A key.** Keep the SSH key in Secrets, with its passphrase, and it is on
  each of your laptops and desktops. See
  [SSH keys in Secrets](#ssh-keys-in-secrets).
- **A password.** Save it in Secrets for that login.

Both need **Keep passwords, notes and SSH keys the same** on, in
Settings › Network.

kakel v0.12.2-beta.31 to beta.33 put your computers' keys on each shared
machine by themselves. This one doesn't. To take them off:

1. Update kakel on all your laptops and desktops: an older one can put them
   back.
2. Open Settings › Network › **Take kakel's keys off your machines**. It lists
   each shared machine.
3. Click **Take off…** for one, or **Take them off all**. kakel signs in there
   and asks what it needs, deletes its own lines from
   `~/.ssh/authorized_keys`, and says what it did. On a Windows server it
   looks in `C:\ProgramData\ssh\administrators_authorized_keys` too. Your own
   lines stay. Where keys of another kakel network are there, as one you had
   before, it names that network and its computers, and asks before it takes
   them off.

A machine you no longer share isn't in the list. Delete the lines by hand
there: these two, and all between them.

    # >>> kakel network …
    # <<< kakel network …

### Your SSH agent on your computers

A kakel card's ⋯ menu has **Forward agent**. Ticked, a window on that
kakel carries this kakel's SSH agent there, so `git pull` in a shell
over there signs in with the keys here. It is set on each kakel by
hand, and never shared.

A `kakel -serve` gives the shells it holds a stable `SSH_AUTH_SOCK` for
each kakel a shell is opened from: `agent.sock`, or one beside it, in
kakel's private folder (`~/.config/kakel/` on Linux;
where that path is too long for a socket, a folder of its own in the
system's temporary folder), or a named pipe `\\.\pipe\kakel-agent-…` on
Windows. A shell outlives
the connection that brought the agent, so the socket stays the same.
It reaches the agent of the kakel the shell was opened from while that
kakel forwards one, and otherwise the agent of the kakel that forwarded
last. With none forwarding it answers as an agent with no keys, and ssh
goes on to its other ways of signing in. On a kakel in a network whose
computer runs no SSH agent of its own, new shells get the same socket
while Everything is on.

Both ends sign only SSH sign-ins. Anything else, the secrets vault's
challenge among it, is refused, so a program over there can't use your
agent to open your vault. Adding, removing and locking keys are
refused too.

### Keys while your laptops are closed

A shell held on a server can still sign in with your keys when every
laptop is closed, in one of two ways.

**Lend your keys.** A kakel left on, as a desktop, lends its keys. Each
of its SSH keys, from its agent and from `~/.ssh`, is listed in
Settings › Network › **Lend your keys**, with three choices:

- **Off**: it isn't lent.
- **Ask each time**: the desktop asks first, ringing as an agent's ask
  does until you have seen it. The question names the kakel asking, the
  server it signs in to and the user, and the server's host key when it
  is known: *nas wants to sign in to github.com as git with …*. Kakel
  can't check that name: it is what the kakel asking says. **Allow**
  signs that one sign-in. **Allow anywhere for 10 minutes** lets that
  kakel sign in anywhere with the key for the next 10 minutes, without
  asking. **Refuse** refuses it.
- **Without asking**: it signs each SSH sign-in at once.

The key never leaves the desktop: the server asks it to sign. A shell on
the server finds the lent keys in its `SSH_AUTH_SOCK`, beside a
forwarded agent's. When two kakels lend the same key, the server asks
one online first. When one can't be reached or won't sign, it asks the
next. A **Refuse** stops it: no other kakel is asked. **Look for keys
again** looks in the agent and in `~/.ssh` again. A `kakel -serve` has
nobody to ask, so a key it lends must be lent Without asking. The kakel
lending must be on.

**Carry keys to your computers.** On a laptop or desktop holding the admin
key, this section lists your other computers, with a tick for each key
file in `~/.ssh`: **Carry \<key\> to \<kakel\>**. Ticked, the private
key is opened here, with its passphrase, and sent inside the SSH
connection between the two kakels, so the hub sees none of it. The
other kakel seals it in a vault of its own, which its device key opens.
It then signs in with the key with every laptop closed and nothing
typed. Untick it to take the key out again.

The risk: while a key is carried, anything run on that kakel can use
it, even a shell that a share guest with Type types into. Carry a key
only to a kakel you trust that much, and prefer a key made for it.

Removing a kakel asks it to take out the keys carried to it, if it can
be reached, and takes them off the list either way. kakel then says to
replace each key: make a new key, put its public key where the old one
is (GitHub, your servers), and take the old one off. The removed kakel
may have kept a copy.

### Passwords, notes and SSH keys on all your laptops and desktops

The passwords, notes and SSH keys in Secrets can be the same on your laptops and
desktops. It is off until you turn it on: the switch **Keep passwords, notes and SSH keys
the same on my laptops and desktops** is at the top of Secrets, and in Settings ›
Network under **Passwords, notes and SSH keys**. SSH keys kept in Secrets go too, each
with its passphrase (see [SSH keys in Secrets](#ssh-keys-in-secrets)). Your
servers carry them sealed, and can't read them.

1. Turn it on, on one computer. The question says who gets them, who can't
   read them (your servers), and that **your recovery sheet opens them too**:
   keep the paper where only you find it.
2. Turn it on on each of the others. Each asks the one that has them, whose
   secrets must be unlocked. That one asks **Give robin-laptop your
   secrets?** Its user always says yes there by hand: **Refuse** is what Enter
   and closing the question do. A computer that it didn't let into the network
   itself shows four words, as a join does, and you pick the same on the one
   that asks. If it shows others, choose Refuse: somebody else may be asking in
   its name.
3. The first time, both keep what they had: an item with the same name and
   different contents is kept twice, the second named after its computer, as
   *GitHub (robin-laptop)*. The line *31 added here, 2 kept twice* has **Show**,
   which lists only those. Remove the ones you don't need; **Close** lists them
   all again.

The line under the switch says how it stands: *The same on robin-laptop.
Checked today at 14:02.*, *Can't reach robin-laptop now…*, or *Locked. Unlock
to get what changed on robin-laptop.* A change made on one goes to the others
when they are next reached and unlocked. An item changed on two computers
before they met is kept twice, and said so. *Syncing with robin-laptop…*
means a change waits for a hub that is reached now; a hub or relay that is
down doesn't keep the line there. *Not synced: the hub didn't take 1 change.
See the Window Log.* means a hub refused a change, as one with no room left
does; the Window Log says why.

- **Keep on this computer only…** in a row's ⋯ menu takes an item out of the
  sync. It asks first, and **Remove the copy on robin-laptop** removes the
  others' copies; without it they keep theirs as it is now, as their own. From
  then on, **nothing else keeps it unless you export it.** With the tick,
  **OK** turns red and Enter cancels: click **OK** to remove the others'
  copies. **Sync with my
  laptops and desktops** in the same menu puts it back. See
  [Secrets kept on this computer only](#secrets-kept-on-this-computer-only).
- A note larger than 60 KiB, or a key file larger than 32 KiB, stays on this
  computer only, and is said so.
- **Remove** removes an item on all of them. For 30 days it is under
  **Recently deleted**, at the top of Secrets, on all of them, and **Put Back**
  brings it back everywhere. An item put back that a removed computer could
  read stays on the list of what to change. An item kept on this computer only
  is removed here alone. **Back**, Escape or Alt+Left goes back to the list.
- **History** in a row's ⋯ menu lists the values an item had, on all of them.
  See [Earlier values: History](#earlier-values-history).
- **Before a password from another computer is first used here**, kakel asks:
  *Use the password nas on this computer?* It names where it goes, and where it
  was saved. Away from home, an address such as 10.0.0.30 can be somebody else's
  computer. Quick Connect, a saved server, an agent's or a tunnel's connection,
  a pick from the saved secrets and Type all ask, once. A password made,
  typed, changed or imported on this computer, or here before syncing was
  turned on, asks nowhere it goes, until another computer changes it, or
  adds a login to it: then that value, or that login, asks. Only a note on
  this computer's own disk lets a password go without the question; where
  kakel can't be sure, it asks.
- **A save that meets a change every time**, as another computer writes your
  secrets again and again, opens the form again with what you typed, and says
  so: save again.
- **When a computer that could read them is removed**, kakel says so, and
  Secrets keeps a list of what it could read, the SSH keys first, then the
  passwords that sign in to your servers. A key isn't changed by a new
  passphrase: make a new key, put it on the servers that take the old one, and
  take the old one off them, then tick it. Change the important ones where you use them, then here
  with **Edit**, which ticks them off; tick one yourself where it doesn't
  matter. The line *robin-laptop could read 45 of these. 3 are ticked off.*
  stays until you are done, also after a restart. If another computer that
  could read them is removed before you are done, the list takes in what it
  could read too, and what was deleted since the first: what you changed with
  **Edit** is ticked off again, as that one could read the new password; what
  you ticked yourself stays ticked. Each of your computers that has your
  passwords, notes and SSH keys has the same list, and asks you about it once.
  A tick on one shows on the others. **All of them are changed** ticks off
  what that computer shows: if another computer has items this one hasn't
  got yet, the line says *2 more are on your other computers*, and the list
  stays until those are ticked off too. Taking the tick off **All of them are
  changed** unticks what you ticked by hand, not what **Edit** ticked; where
  a click would change nothing, it is greyed out and says why. So the
  list stays if the computer that removed is lost too. Once all is ticked off,
  the list goes, and comes back if a tick is taken off on another computer,
  or an item it could read comes in late. An earlier value put back from
  History is no longer ticked off, as the removed computer may have read it.
  The list holds no name and no password: only which items are on it, sealed
  like them, so a computer removed can't read it, nor say that you are done,
  nor put a computer on it. A computer recovered from a newer sheet keeps a
  removal from before it too, as *a computer removed earlier* where it has
  no name. Each network has a list of its own. With syncing off, the list is
  kept on that computer alone.
- **Turning it off** on a computer leaves its passwords, notes and SSH keys there, and
  the others keep their copies. What you change on one no longer reaches the
  other.

#### SSH keys in Secrets

An SSH key in Secrets is its key file, still locked, and the passphrase that
opens it, kept as one. While your secrets are open, kakel signs in with it
everywhere it signs in: connections, jump hosts, copies and tunnels. On your
other computers it never writes it to a file: it is unlocked in memory only,
and forgotten as the secrets lock.

- **Add SSH Key** at the top of Secrets asks for the key file and its
  passphrase. A passphrase saved for that file already comes with it, so leave
  the field empty then. kakel checks that the passphrase opens the key and
  says so plainly if it doesn't. The file stays where it is: kakel never
  changes or removes a file in `~/.ssh`. While syncing is on, **Keep on this
  computer only** keeps it out of the sync from the start. While syncing is
  off, **Keep on this computer only** in a key's ⋯ menu does the same before
  it is turned on.
- **A passphrase you saved for a key file** becomes an SSH key, with the file
  it opens, when syncing is on, and goes to your other computers. One whose file
  isn't there, or that doesn't open it, stays a passphrase on this computer,
  and its row says why.
- **Edit** gives a key another name, or a new passphrase, which locks the key
  file in Secrets anew. The others get the new file, and still sign in with it.
  The file in `~/.ssh` keeps the old passphrase.
- **Save as File…** in a key's ⋯ menu writes its key file, still locked, for
  you alone to read. It never writes over a file that is there.
- **Never kept as an SSH key:** the network's admin and device keys, keys
  carried to a kakel, and a key that unlocks your secrets. Adding one says why.
- **The order keys are tried in.** The key named for the server goes first,
  then the one that let you in there last time, then your key files and your
  SSH agent's keys, as before, and the SSH keys in Secrets after them. A server
  that hangs up after too many keys it doesn't take is connected to again with
  the keys not tried yet, twice at most. A password is asked for only once the
  keys are used up.
- **A key in Secrets twice.** Adding a key Secrets has already says so, and
  adds nothing. The same key made an SSH key on two computers at once becomes
  one at the next sync, where its passphrase is the same on both, with the
  notes, places to sign in and earlier values of both; every computer keeps
  the same one, and the other isn't in Recently deleted, as you removed
  nothing. With two passphrases both stay, as each opens a file somewhere.
- **A synced SSH key never unlocks your secrets**: it would let each of your
  computers open them. Add a key kept on this computer only for that.
  If a key that unlocks this computer's secrets comes from another computer,
  kakel keeps it but doesn't sign in with it here, and says to add another way
  to unlock them and remove that key from them.
- A security key (`sk-…`) can't be kept: it signs only through your SSH agent.

#### Earlier values: History

Each item keeps every value it had, until you forget them. **History** in a
row's ⋯ menu lists them, the newest first, each with when and on which
computer it was replaced, and what the change changed: *Password changed*,
*Name and notes changed, was named Work mail*, *User changed, was for robin*.
A new passphrase on an SSH key says *Passphrase changed*: it is the same
key. Of a value kept before kakel noted what changed, the row says nothing
of it. It works with syncing off too.

- **Show** folds the value open under its row, and **Hide** folds it away.
  **Copy** puts it on the clipboard for 30 seconds, as Copy of the item does.
  For an SSH key, they show and copy its passphrase. Where the notes or the
  places to sign in changed, Show shows what they were too. Back, the lock,
  or closing the Secrets tab or moving it to another window hides every
  value again.
- **Put Back** makes the item as it was then: every field, and for an SSH key
  the key and its passphrase together. That is a change too, so what it
  replaces goes into History. An earlier passphrase of a key file that has
  since become an SSH key can be shown and copied, but not put back.
- **Forget History…** asks first. It clears the history here and on all your
  other laptops and desktops, also those that are off or locked now: they
  forget it as they are next reached and unlocked. It can't be undone. A value
  replaced on another computer before it heard of the forgetting is kept. If
  a value comes in while it asks, nothing is forgotten, and it says so: ask
  again.
- Every field counts: a new name, user or note keeps the item as it was. A
  save that changes nothing keeps nothing. Syncing, and kakel naming an item
  after its computer, as *GitHub (robin-laptop)*, keep nothing either.
- Two changes made apart on two computers are both in History on both, each
  saying what it changed.
- An item under **Recently deleted** keeps its history, and **Put Back**
  brings it back with it. Removed for good, it goes with the item.
- **An item kept on this computer only** keeps its history on this computer
  only too. **Forget History…** on it forgets those it had before it was kept
  on your other laptops and desktops too. **Sync with my laptops and
  desktops** then asks: the tick **Send its earlier values too** is off.
  Unticked, they are forgotten, here and on the others.
- **The export** has no history, and says so where an item has one. A
  backup of the vault file has the history as it was.
- **Limits.** Your network holds a great many earlier values, up to 32 MiB.
  Past that, or for one too large by itself, they stay on this computer, and
  History says so. The change itself syncs as ever, and Forget History on
  another computer still reaches them.
- **After a computer is removed**, the list of what to change says that it
  could also read the earlier values.
- A kakel from before History refuses a vault file that has one, rather than
  drop it. Update all your computers.
- Agents never see an earlier value: no tool of kakel's MCP server reads one.

### Programs on your other computers

A kakel offers a port to your other computers, as T3 Code at
`127.0.0.1:3773`. Each other kakel lists it in Settings › Network,
under Programs on your other computers. Turn it on there: that kakel listens on
`127.0.0.1` at the same port, and carries each connection to the kakel
offering it. So T3 Code on your desktop links to `localhost:3773`, with
no Tailscale. Turned on, a port opens each time kakel starts, unless
you untick Open at start. If something else listens on that port
already, kakel says so, and in the Window Log. It never picks another.

On a server, turn a port on with `-use-port`, once for each port: the
offering kakel's name, a slash, and the port's name.

    kakel -serve -use-port 'nas/T3 Code'

It opens at each start. Given or not, `-use-port` is the whole list of
the ports it turned on: one it turned on and no longer names is turned
off. Ports turned on in Settings are never touched.

Share a program in Settings › Network, under Programs this computer shares: a
name, as T3 Code, an address, as `127.0.0.1:3773` or `socks`, and
**Share**. **Stop sharing** takes it back. On a server, give it to
`kakel -serve`, once for each port:

    kakel -serve -offer-port 'T3 Code=127.0.0.1:3773' -offer-port 'LAN=socks'

The ports it is given are all it offers: started with none, it offers
none. `LAN=socks` offers a SOCKS proxy, which reaches anything that
kakel reaches: its LAN, its own services on `127.0.0.1`, and link-local
addresses such as `169.254.169.254` too. Offer one only where you want
that.

**Share this computer's SSH** looks for an SSH server here and offers it
as a port called SSH, at `127.0.0.1:22`. Your other computers then see it
under Programs on your other computers too. If none runs here, kakel says so and how
to turn one on: on Windows that is the optional feature OpenSSH Server.

Your other computers reach a port only while Everything is on at the kakel
offering it, as they come in through it. While it is off, Settings ›
Network says so under Programs this computer shares, with a button that turns
it on. On the kakel using the port, a connection that fails is said
beside the port, and in the Window Log.

The kakel offering a port connects only to the address it offers, and
only for the kakels of your network, and for your phones once you give
the port a phone address: see [Phones on your
network](#phones-on-your-network). A kakel you remove loses its ports
at once. Your computers never turn a port on by themselves: you do, on each
kakel. If the kakel offering a port changes where it listens on yours,
or makes it a SOCKS proxy or stops, the port turns off on yours and
stops opening at start. kakel says so: turn it on again if you want it.
A port `-use-port` turned on is taken again at the next start.

Plain ssh reaches a kakel of your network too, with `kakel -relay-pipe
<name>`: see [Tunnels with plain ssh](#tunnels-with-plain-ssh). It
tries the network's hubs in order. Let your own ssh key in on that
kakel first.

### Phones on your network

A phone opens T3 Code, or any other port your computers offer, from mobile
data or Wi-Fi, and kakel itself in its browser: your computers' terminals
and files (see *kakel on the phone* below). It needs no app of kakel's and
no Tailscale, just the **WireGuard**
app from the Play Store or App Store. The phone's tunnel ends at one of
your network hubs, and the hub carries each connection to the kakel
that offers the port.

In short: run the hub's WireGuard, give a port a **phone address**,
add the phone, and scan its codes. All of it is in Settings › Network, on
a laptop or desktop holding the network's admin key. A server only lists
the phones and addresses. Each change asks to unlock your secrets if
they are locked, as the admin key is there.

The examples have two hubs, `home.example.net:7443` at home and
`picard.example.net:7443` on a rented server. For phones, a hub and its
tunnel are named by the first part of the hub's host name: **home** and
**picard**. They are not named after your network: that name is sealed,
and the hubs never learn it. Two hubs with the same first part show
their whole names, and a hub named by a bare address shows that.

#### Let a hub take phones

Start the hub with `-wireguard-listen :51820`, and open UDP 51820 to it:
see [Setting up your network hubs](#setting-up-your-network-hubs).
Then look at its row in Settings › Network › Every hub, in order:

- *runs WireGuard · not in the network yet*: click **Add to the
  network**. That writes the hub's WireGuard key and port in the
  roster.
- *WireGuard for phones, on UDP 51820*: it is ready.
- Neither line: it isn't reached now, it runs without
  `-wireguard-listen`, or its program is too old.

If the roster names the hub by an address no phone on mobile data can
reach, as `192.168.1.5:7443`, `nas.local:7443` or a Tailscale `100.…`
address, kakel asks for a **public name or address** that leads to it, as
`home.example.net`. Give it without a port. Phones use that name, and
your computers go on as before. Add a phone shows it later, to change.

#### Give a port a phone address

Phones reach the phone addresses and nothing else. The list starts empty.

1. Share the program on the computer that has it, under **Programs this computer shares**, or with `kakel -serve -offer-port`: see [Programs on your other computers](#programs-on-your-other-computers). A SOCKS port can't have a phone
   address.
2. Turn **Everything** on at that kakel: phones come in through it. While
   it is off, Programs this computer shares has a **Turn Everything on** button
   there. A kakel started with `-serve` has it on.
3. Under **What your phones can open**, on a laptop or desktop, click **Add a
   program…**.
4. Pick the computer and the program. kakel fills in a free address. You can
   change it.
5. Check the hubs after **Through**. A lit one carries the address.
   A new address starts with your first hub alone.
6. Click **Add**.

**A port keeps its own number.** T3 Code at `127.0.0.1:3773` on the
desktop gets `10.98.99.2:3773`, not port 80. Apps that pair with a phone
expect that. **Ports share an address**: the desktop's next port, at
8080, gets `10.98.99.2:8080`, and the first port of nas gets
`10.98.99.3`. Two ports can't be had. One offered at 443 gets 8443, and
one offered at 53 gets 5353. Addresses run from `10.98.99.2` to
`10.98.99.254`, and the network takes 128 of them.

An address is for every phone: there is no choice per phone. Its ⋯ menu
has **Copy link**, or **Copy ssh command** for SSH, **Name…** and
**Delete**. Its row says what keeps phones from opening it, as when the
kakel is offline, Everything is off there, or the port is no longer
offered.

**Through: which hubs may carry an address.** Click a hub to have
it carry the address. kakel says first what that means, with **Allow** and
**Cancel**. Think before you let a rented server carry T3 Code:

- The hub ends the tunnel, so it **can read what the phone sends**, and
  what comes back. Plain `http` pages, their sign-ins and their text are
  open to it.
- Whoever controls the hub can **open the addresses it carries as if
  they were your phone**. T3 Code runs commands on your computer, so they
  could too.
- **SSH is safe through any hub.** It is encrypted all the way to the
  kakel's SSH server and has a sign-in of its own.

So let home carry T3 Code, and let picard carry SSH. Let picard carry T3
Code only if you trust that server as you trust your own computer. The
hub refuses an address it may not carry, and the kakel offering the port
checks it again. **Phones open new programs through home.** says where a new
one starts, and **Change…** beside it picks other hubs. The line shows
once you have more than one hub.

#### Add a phone

The first step, **Computers**, asks which computers the phone may use with
kakel in its browser: **All my computers** (also ones you add later), **Only
these**, with a tick for each, or **None**. With a computer picked, **Ask
for a PIN when kakel is opened on the phone** is ticked to begin with. With
None the phone opens only programs, and the last step is the start page as
before. **Other programs, such as T3 Code** folds out what the phone opens
besides; it is open with None.

The phone acts as you. From a computer it may use, it reaches your other
computers as you can there, by SSH or otherwise: the ticks pick what kakel
opens on the phone, not a wall around it.

While your phones can open nothing, that fold asks what the phone
should be able to open. Tick the programs your computers share. For another
program on this computer, type its port: the number the program itself
answers at, often 22 for SSH, and 8080 or 3000 for a web page. It isn't the
port you opened in your router. Your other computers and all your phones can
open that program too. For a program on another computer, share it there
first, under **Programs this computer shares**: it then shows here with a
tick. You can also go on with nothing picked, and add programs later. Every
hub carries what you pick here. If the phone isn't added after all, kakel
takes back what the page shared.

1. Settings › Network › Phones › **Add a phone…**. Type what you call it,
   as pixel. Meanwhile kakel tries each hub's tunnel and says how it
   went:
   - *Home answers on UDP 51820 from outside (picard tried it).* One
     hub tried the other over the internet. The phone will get in on
     mobile data.
   - *The phone can't get in to home from the internet: check the router
     forwards UDP 51820 to the hub's box.* Fix the forward or the
     firewall, and click **Try again**.
   - *kakel can't check from here whether the phone gets in over mobile
     data.* You have one hub. Try it with the phone's Wi-Fi off once you are
     done.
   - *Home also answers from this Wi-Fi.* The phone can use home at home
     too.
   - *From this Wi-Fi, home can't be reached by its public name, as with
     many routers.* Many routers don't take in what your own network
     sends to your public address. Mobile data still works. On this Wi-Fi
     the phone needs picard.
2. Click **Show the code**. The first code is for home. On the phone, open
   WireGuard, tap **+**, then **Scan from QR code**, and scan it. Name the
   tunnel `home` and turn it on.
3. kakel ticks *pixel reached home* and slides on to picard's code. Scan
   that the same way and name it `picard`. Android runs one VPN at a time,
   so turning picard on turns home off. **Next** goes on without waiting.
4. The last code is the start page's link, `http://10.98.99.1`. Leave one
   tunnel on, scan the code with the phone's camera, and open the link. Add
   the page to the home screen. Click **Done**.

The code is the phone's key: show it to nobody else. It has no time limit.
It is never on the clipboard, and kakel writes it to no file of its own.
You can close the page before the last code: the phone stays in the
network, and **Show the codes again…** has the rest.

#### kakel on the phone

With a computer picked, the last step of Add a phone is **kakel on the
phone**: a code to scan with the phone's camera, not with WireGuard. It
opens kakel in the phone's browser, which asks for a new PIN, twice. Then add
the page to the home screen (iPhone: Share, then Add to Home Screen;
Android: ⋮, then Add to Home screen) and open kakel from there. Each browser
that pairs is listed with its time; four at most at once. kakel opens only
while WireGuard is on, with the tunnel named after the hub, as `home`: if
the page doesn't load, open the WireGuard app and turn `home` on.

Where the phone has codes for several hubs, the code pairs through the
first hub that shows kakel, which the step names. Open kakel through that
hub's tunnel: through the others, kakel can't open on that phone yet.

Pair from a computer the phone may use, while the page is open. The code
holds a secret that changes every 10 minutes and is gone once you close the
page, and a few wrong tries make a new one. Before you scan, the page says
what would keep kakel from opening: the hub can't reach this computer, or
Everything is off.

kakel opens only through a hub ticked under **Phones reach kakel through**,
under the phones: whoever runs a ticked hub could use your computers
through your phones. A hub on one of your laptops or desktops, or on a
server of yours at home, is ticked as the first phone with kakel is added,
and the page says so. One kakel can't tell is yours, as kakel-relay on a
rented server, starts unticked: tick it on the last step or under the
phones if it is yours. A phone that scanned its WireGuard code before its
hub was ticked needs that code again: the page and the phone's row say so,
and **Show** or **What it can use…** shows it. Giving a phone from
before computers in **What it can use…** ticks your own hubs in the same
change, as adding a phone does, so its code is scanned once.

Each phone's row says what it may use, as *all your computers · via home ·
2 min ago*, *laptop and nas*, or *programs only*. Its ⋯ menu has:

- **What it can use…**: the same choices as the first step. Saving changes
  them in one roster version and keeps the browsers paired. Where the phone
  now needs a browser paired, a PIN chosen, or its WireGuard code again,
  the codes show again.
- **Show the codes again…**: both codes, and the second pairs another
  browser and sets a new PIN. A browser paired already can scan it too,
  after **Forgot the PIN?** on the phone, or while the phone waits or is
  locked: it chooses a new PIN, which ends the lock on every computer. The
  phone's other browsers are then asked for the new PIN.
- **Unlock**, while the phone is locked after too many wrong PINs.

A computer whose kakel is too old for the phone is named on the first step
and on the phone's row: update kakel there.

#### The start page

`http://10.98.99.1` works while a tunnel is on. It says which hub you are
in through, and lists every phone address, with a link to each page and an
`ssh` line for SSH. A port its kakel offers at 443 has an `https` link,
and the others `http`. A browser may warn about the `https` one, as the
certificate there is for another name. A green dot means that the port's
kakel is on this hub now. An address this hub doesn't carry is grey,
as *Only through home*.

The page doesn't say which kakel a service is on. A hub isn't told your
computers' names, so it can't. T3 Code on desktop and T3 Code on nas are both
*T3 Code*, and only the address tells them apart. **What your phones can open** says
which is which. To tell them apart on the phone too, offer the ports under
names of their own, as *T3 Code nas*, or turn names on: see [Names instead
of numbers](#names-instead-of-numbers). The hubs are told either one.

When an address can't be reached, the phone gets a short page that says
why: the kakel is away, with when it was last seen, Everything is off
there, the port is no longer offered, or this hub doesn't carry it and
which tunnel to turn on. SSH gets no page: its connection is closed at
once.

**Open a pairing link** on the page is for apps that pair with a link to
their computer's own address, as T3 Code's
`http://192.168.1.20:3773/pair#token=…`. The phone can't reach that
address. Paste the link there, and the page opens it at the phone address
with the same port. The change is made on the phone, and the part after
`#`, which holds the token, isn't sent to the hub as the link opens.

The page opens the link at once when one service alone is known to be on
its port. Otherwise it asks which one you mean, as it always does for a link
to port 443. Pick the service the link came from, since that service gets the
token. Don't paste a link for a computer that has no phone address: the
page can't tell, and may open another service on the same port.

In an app that asks for an address, give the phone address with its port, as
`http://10.98.99.2:3773`.

The pages are plain `http`, so Chrome shows "Not secure". The tunnel is
encrypted as far as the hub. From there the connection goes on to the
kakel over TLS.

#### Which tunnel to turn on

Both tunnels give the phone the same addresses, so links and home screen
icons work through either.

- **home** is the one to leave on. It carries your addresses from the
  start, and its hub is your own box.
- **picard** is for when home is out: the power, the internet line or the
  box. It is also for your own Wi-Fi when the router doesn't send home's
  tunnel back in. It carries the addresses you let it.

The WireGuard app doesn't switch by itself. Some more to know about the
phone:

- **After your home's public address changes**, turn the tunnel off and on.
  Android's WireGuard app looks up `home.example.net` only as the tunnel is
  turned on.
- **Tailscale is a VPN too**, so turning on a WireGuard tunnel turns
  Tailscale off on the phone, and the other way round.
- Only `10.98.99.0/24` goes through the tunnel. The phone's other traffic
  goes out as before.

#### SSH from a phone

Click **Share this computer's SSH** under Programs this computer shares, or start
a server with `kakel -serve -offer-port 'SSH=127.0.0.1:22'`. Give the port
a phone address. It is at port 22, so an SSH app, as Termux, reaches it
with the user name you have on that computer:

    ssh user@10.98.99.3

That is the computer's own SSH server. It asks for a key or a password as it
always does: being in your network signs nobody in to it. Your other computers
see the port under Programs on your other computers too.

#### Names instead of numbers

**Names for phones**, under What your phones can open, is off at first. Turned on,
each address has a name made from the port and the kakel, as
`t3.desktop.kakel` for T3 Code on desktop. **Name…** changes it. The port
stays: `http://t3.desktop.kakel:3773`. The start page is at
`http://start.kakel`. Type the `http://`: without it a browser may search
the web for the name.

It has a cost:

- The phone asks the hub for **every** name it looks up while the tunnel
  is on, not just yours. The hub sees them all.
- If the hub is down, the phone can look up nothing until you turn the
  tunnel off.
- Every hub is told the names, with your computers' names in them.

A phone added while names were off doesn't know them. Choose **Show the
codes again…** from its menu, delete its old tunnels in the WireGuard app,
and scan the new codes. The same holds when you turn names off: until then
a phone with the old codes can look up nothing while its tunnel is on.

**Private DNS.** A phone with a provider set in Android's Settings ›
Network & internet › Private DNS asks that provider, so the names don't
work on it. The addresses always do.

#### Your phones

Each phone has a row under Phones. It says which hub it came in by last,
as *through home · handshake 2 min ago*. A handshake is the tunnel
starting up or renewing its keys. The dot is lit when the last one is under
3 minutes old. The tooltip says where the phone came in from.

**Is somebody else using the code?** The Window Log has a line each time a
phone comes in through another hub, or from another address, than the
last time. The line says when, and where it was before:

    the phone pixel came in through home from 198.51.100.7:40112 at
    14:02:10, then through picard from 203.0.113.9:51900 at 14:03:05

Most of these are ordinary. Your phone gets a line when it moves between
Wi-Fi and mobile data, and when you turn the other tunnel on. The number
after the last colon is a port, and a new one counts as another address: it
may change when the tunnel is turned off and on, or the phone has slept.

Look for one phone in two places: lines that go back and forth between the
same two addresses while your phone stays where it is. Then somebody else
has its code. Choose **Give it a new key…**.

- A phone has one line a minute at most. Its next line has every move since,
  or the first and the newest ones and how many more there were.
- kakel remembers where each phone was. A move made while kakel was closed
  gets its line once kakel reaches the hub. A hub tells only where the
  phone came from last, so what it did before that is in the hub's log
  alone.
- A copy used at the same time as your phone, from the same hub, may show
  only now and then: kakel hears from a hub every 15 seconds.
- Only a laptop or desktop in the network hears of the phones.

The ⋯ menu has:

- **Rename…**: the name is for your computers. The phone stays as it is.
- **Show the codes again…**: for a tunnel you skipped, a hub you added
  since, or a WireGuard app installed anew. If the app has a tunnel of that
  name, delete it first. Only the kakel that keeps the phone's key shows
  them, and the menu elsewhere says which that is.
- **Give it a new key…**: the old codes stop working on every hub, and
  kakel shows new ones. Do this when somebody else may have seen a code.
- **Remove from network…**: for a lost or sold phone. Its tunnels stop on
  every hub at once and its open connections end. What it opened before,
  it may have kept. Delete the tunnels in the WireGuard app by hand.

If a hub is out of reach as you remove a phone or give it a new key,
kakel says so. The old key works on that hub until a kakel of yours
reaches it again, but your computers refuse a removed phone once they know.

#### When a key is lost

**A phone's key** is in the secrets of the kakel that added it, as *Phone
key: pixel*. kakel never shows, copies or types it: it goes out in the
codes alone. **Export Secrets writes it in the file, in plain text**, with
all your other secrets. Whoever has that file can come in as your phone, so
remove the file once you have used it. Importing the file brings no phone
key back.

- **The kakel that kept it is lost.** The phone goes on working. To see
  codes again, choose **Give it a new key…** on another laptop or desktop
  of your network, which keeps the key from then on.
- **You remove that kakel from the network.** The question names its
  phones and has a tick, **Give pixel new codes here**. Leave it ticked: the
  old keys, which that kakel still holds, stop working, and kakel shows the
  new codes to scan. If this kakel holds no admin key, there is no
  tick: give each phone a new key after.

**A hub's WireGuard key** is the file `wireguard_key` in its `-dir`. Back
it up with the hub's other files. A hub that lost it makes a new one at
its next start, and no phone gets in by it. Its row under Every hub, in order then says
*its WireGuard key is not the one the network has for it*. If you know why
it changed, click **This hub's WireGuard key changed…**. Then choose
**Show the codes again…** for each phone, delete that hub's old tunnel in
the WireGuard app, and scan its new code. Its other tunnels work on. If you
changed nothing on that hub, find out why first: whoever holds the new
key reads what phones send through it.

### Remove, replace and recover

- **Remove from network…** in a kakel's ⋯ menu on its card takes it
  out, after asking. Do this for a lost or stolen laptop. The question
  says what the kakel may already have reached, and kept: the network's
  shared settings (the machines, their addresses, users, folders and
  host keys); for a laptop or desktop, windows with Everything on your
  computers and the shared machines that know its key; for a server, the
  shared machines it was ticked for, and your SSH agent while a kakel
  connected to it forwarded one, any key lent to it Without asking or
  allowed anywhere for 10 minutes, and the ports of your computers it
  turned on. Removing can't take back what it
  copied. If it keeps the keys of phones, the question names them: see
  [When a key is lost](#when-a-key-is-lost). From then on the hub refuses it, your computers hang up on it,
  and what changes after is sealed with a new key it never gets. Its key
  leaves the shared machines, and a forwarded agent no longer answers
  it. Replace any key carried to it, as above. Removing the last laptop
  or desktop, or removing from a kakel with no admin key, asks for the
  recovery code. A new code replaces it, shown once. The question also
  lists the computers and hubs that this one let in. None is ticked: tick
  those that go with it.
- **Leave…** in Settings › Network › This kakel, or `kakel -network-leave` on
  a [server](#a-server-leaves-its-network), takes this kakel out of its
  network, here only: it removes the kakel's own copy and its keys, the
  admin key and phone keys in your secrets, and the hub on this computer,
  after asking. No hub needs to answer. Use it when the hub
  refuses this kakel and nobody can remove it. What couldn't be removed is
  named afterwards, as keys in secrets that are locked. Your other computers
  still list it, so remove it there too. To come back, join with a new
  invite. When the last computer leaves with the only hub, the network ends:
  the question says so, and your recovery sheet can't bring it back.
- **Replace this kakel's keys…** in Settings › Network › This kakel
  makes new keys for this kakel, and a new admin key, and signs them
  into the roster. The old ones are refused from then on, and the
  network's data key is replaced too. Your other computers follow with no
  question.
- **Replace certificate…** on a hub's row in Settings › Network ›
  Every hub, in order, as above.
- **Recover a network**, when every laptop and desktop is lost: see
  [Everything is lost](#everything-is-lost).

#### Secrets kept on this computer only

A secret kept on this computer only is in `secrets-here.json`, in kakel's
private folder, and nowhere else: not in your synced secrets, not on your other
computers, and not in a copy of the secrets file. Copies your other computers
kept when you took it out of the sync stay as they were then, unless you ticked
**Remove the copy on …**. **Nothing else keeps it unless you export it.** Export Secrets writes it, with *yes* in the `here` column, and
importing that file keeps it on this computer only again.

If the file is lost while kakel is closed (a cleaner, a new user profile, a
home folder put back without its local part), the secrets say so at the next
unlock: *2 secrets kept on this computer only are missing*. Put the file back,
or import your export; OK stops it being said. While the file can't be read,
an import leaves those secrets out and says how many, and the synced secrets
that may be one of them wait until it can.

### Everything is lost

A fire or a thief took every laptop and desktop. Two things bring your
network back: the **recovery sheet**, and one of these: a computer of the
network that is left, also a server, or a **backup file**. Without the
sheet nobody can recover it. With the sheet alone, and nobody left and no
backup, nobody can either: the sheet holds the key, not your network.

**The recovery sheet** is shown when you make a network, and each time its
code is replaced. It says the network's name, the hub's address and UDP
port, the hub's door key and the recovery code. A network with a hub has
the hub's address and fingerprint on it too. Print it or write it down.
**Copy** and **Save as a file…** help with that: whoever has the file can
take over your network, so delete it once it is printed. kakel doesn't keep
the code, so it can't show it again.

When the network's name, or the hub's address, port or door key changes,
kakel says once that your sheet is old. So it does for a sheet that an older
kakel made. Settings › Network › Recovery sheet says it as long as it is so.
Click **Make a new sheet…** there and type the code of the old sheet. The new
one has the same code, and the old one still opens your network, if you
know what changed. If you lost the sheet, kakel can't make one. Make a new
network then, while your computers still work.

**A backup file** holds this computer's copy of the network: who is in it,
the shared machines and the keys. Only the recovery code opens it. **Save a
backup…** is beside the sheet, and under Recovery sheet in Settings ›
Network, which says how old the last one is. What came later isn't in it.
Keep it away from your computers, as on a USB stick. You need one if no
server is in your network. After the code is replaced, the old file opens
only with the old sheet: save a new one.

**To recover**, install kakel on a new computer, at home if you can:

1. In Settings › Network, click **Recover a network**, and type or paste
   your sheet, or open it with **Open a file…**. With the code alone, type
   the hub's address, port and door key too, if you know them.
   A backup file needs only the code: open it there.
   On a computer with no secrets yet, choose their passphrase on the same
   page, typed twice: they keep the network's new key, and your synced
   passwords, notes and SSH keys once they are back. Secrets that are there but locked
   are unlocked when you click **Next**.
2. This computer takes the place of the lost hub, on the same port. On your
   router, forward that UDP port to this computer. The page says to which
   address. Computers at home come without it.
   A hub that still runs is found too, and stays your hub.
3. The computers that are left come by themselves, within a minute or so,
   and hand over their copies. Each must be on, and have this version of
   kakel or a newer one. Wait for all that are left: each may know something
   the others don't. A backup file can be opened here too, and the newest of
   everything counts.
4. Click **Next**. kakel lists every computer, hub and phone in the network.
   Each says who let it in and when, as far as the copies tell: untick also
   what a stolen computer let in, if you don't know it. The list says where
   this computer becomes the hub: at the address on your sheet, also when the
   network says another. Untick what is lost or stolen, and click **Recover the
   network**. Until then nothing has changed.
   A computer that was removed may go on with a list of its own. Then the list
   says that the network went two ways. What one side removed isn't ticked, nor
   what came through it, and the row says who removed it. Tick what you still have.
5. The old code is used up. Put the new recovery sheet on paper, and destroy
   the old one. The computers that are left follow by themselves, with no
   question. Your phones need new codes: choose **Show the codes again…**
   from each phone's menu.

If a hub of the network still runs, kakel finds it with the sheet
and recovers through it, and it stays your hub. Only a hub that your network
names counts, and the newest list that anybody has. Untick that hub in the list,
and this computer takes its place. When the list says that it has to stay
ticked now, its row says why, and what to do later. If it doesn't answer as you
click **Next**, kakel asks: turn it on and **Try again**, or say that **It is
gone for good**. Then this computer takes its place, and the list says so. A
sheet of an older
kakel doesn't say where the hub is: click **My hub still runs…** and type
its address and fingerprint. For one on UDP alone, give its UDP port in the
address, as `home.example.net:51820`, and its door key: `kakel -relay` keeps
it in `door_key` in its `-dir`. An older hub gives the computers' names only
once this computer is in the network. Then the list says so, and you can leave
all ticked, and remove the lost ones afterwards. Keep that hub ticked
too: without it the names and the shared machines are lost. Move the hub
afterwards.

**A network whose only hub is an older one on a server**, run with
`kakel -relay -network-listen`, comes back through that hub, or from a backup
file. If the hub is gone, the computers that are left don't find the new one
by themselves. On each, leave the network, and invite it again.

What can go wrong:

- **The code isn't right.** kakel says so at once: check what you typed. A
  mistake elsewhere on the sheet can't be found that way. If nobody comes,
  check the port and the door key that the page shows against your sheet.
  **Cancel** to correct them: what you typed is still there.
- **The sheet was replaced by a newer one.** A computer that calls proves so,
  and hands over nothing. Look for the newer sheet.
- **It takes long.** kakel asks all hubs at once, and gives them 15
  seconds. **Cancel** works meanwhile. Those that don't answer are named over
  the list.
- **The UDP port is in use** on this computer. Close what uses it, and kakel
  tries again.
- **A computer doesn't come.** Update kakel on it, and see that it is on. A
  computer elsewhere needs the port forward. If your home has no name and its
  address changed, it can't find you: bring it home, or add it again later with an invite.
- **You close kakel halfway.** Before you click **Recover the network**, nothing
  has changed, and you start again. After it, kakel goes on at the next start.
- **The hub doesn't say whether it took the recovery.** kakel keeps what you
  signed, with the new sheet, and asks until every hub that was given it has
  answered.
- **The computer's disk is full** just as the network is kept, or another
  program has a file of kakel's open. kakel says so, and keeps what you signed,
  with the new sheet, for another try. **Cancel** doesn't throw it away.
- **You opened an old backup.** What changed after it is lost, unless a
  computer that is left knows it. Computers that joined later must join again.

If kakel can't check the recovery against every hub for an hour, Settings ›
Network says *A recovery waits*, with **Take it anyway**: take it only if those
hubs are lost for good, since someone may be blocking them.

**What a thief gets.** A backup file opens only with the code. What each
kakel keeps for a recovery is of no use without the code either. Your computers
hand a copy only to a computer that proves that it has the sheet. So the sheet
is the one thing to guard: whoever has it, and reaches one of your computers or
a backup, has your network.

### Share links beside the network

Share links to people work as before. A link always goes through a
public relay from the relay list, never through a hub. So a
phone on mobile data opens a link to a window on a server kakel and
types there, while your laptop's network kakels keep working through
the hub. People are never part of the network: they are
guests on a link.

## Running kakel on a server

kakel runs on a server with no screen as a service. Your laptop's kakel
connects to it and opens shells there. Start it with:

    kakel -serve -relay https://relay.example.com/k/SECRET

It opens no window and needs no display and no GL. It turns Everything
on through the relay, and prints how to connect:

    kakel is serving Everything.
      Link:      https://relay.example.com/k/SECRET#7KQ2-M9XD+AB3C-DE4F-GH5J
      Code:      7KQ2-M9XD+AB3C-DE4F-GH5J, on the relay at relay.example.com
      Host key:  SHA256:…

On the laptop, paste the link into Connect to Another kakel, or pick the
relay and type the code. Check the host key against the one printed.

Connecting opens the server's tabs on the laptop, as they are there.
It opens a new shell only when the server has none. The laptop saves
the server in Machines the first time. When you quit the laptop's kakel
while it is connected, it connects again the next time it starts, and
opens the server's tabs again. A server that isn't there yet, as after a
power cut, is connected to once it is: until then its card says that
the connection is lost, and no notice comes for each try. One you
disconnected stays off, and one you removed from your network is never
connected to again. A new address, key or **Through** you save for it in
Machines is used from the next try on.

**When the connection drops.** Close the lid or lose the network, and
the laptop's kakel connects again by itself. Nothing asks first. It
tries soon at first, then less often, at most a minute apart, and at
once when the laptop wakes, its network changes, or your network's hub
says that the kakel is there again. On waking it also checks that a connection
still answers. If none comes within 5 seconds, it connects again. Each
pane it had open says Reconnecting… while it waits, then shows the same
shell again. This holds for any kakel you
reach with your own key. A share someone else let you into still asks
before it connects again. Disconnect or Clear on the server's card in
Machines stops the tries. Quitting kakel stops them too, and the next
start takes them up again.

Some sign-ins need you. The server's key may have changed, your key may
need its passphrase, or the server may no longer let your key in. Then
kakel stops trying and says why. A kakel of your own network that doesn't
let your key in is tried on, at most a minute apart: after a restart it may
not have turned Everything on yet. The panes end and offer Reconnect.
Choose it in any of them to sign in, and every pane shows its shell
again.

**Tunnels come back too.** Tick Connect automatically on a tunnel or
SOCKS proxy, in its machine's pane, and it opens whenever that machine
connects. It also comes back after the connection drops, to a kakel or
to a plain SSH server. While it waits, it says Reconnecting.

- kakel tries soon at first, then every 30 seconds, and at once when the
  computer wakes or its network changes, as when a VPN comes up.
- A server that doesn't answer for about half a minute counts as
  dropped. Its shells end then, as with any lost SSH connection.
- Disconnect, Clear, and closing the waiting tunnel stop the tries.
- If signing in needs you, for a password that isn't saved, say, kakel
  stops and says so. Connect to the server, and its tunnels open again.
- A server with no such tunnel is not connected to again.

kakel also connects to a saved SSH server with such a tunnel as it
starts. The first try may ask for a password or a passphrase. If the
server isn't there yet, as when the VPN isn't up, kakel keeps trying as
above, without asking again. Unticking Connect automatically, or
forgetting the tunnel, stops the tries.

**Files on another kakel come back too.** A file browser open on one of your
kakels shows its folder again once the connection is back. While it waits,
it says Reconnecting. A file browser on a server stays off when the
connection drops: press `F5` in it to connect again. kakel doesn't sign in to
a server by itself for files. With a tunnel there that connects
automatically, the files come back with it.

**The first kakel in.** On a new server no key may connect yet. So the
link carries a one-time code after the `+`. The first kakel that
connects with it is let in, and its key is added to Everything's keys.
From then on that kakel connects with its key alone, and the code lets
nobody else in. Twenty wrong codes use it up, and kakel then ends with an
error, so a service manager starts it again with a new code. Each start
with no key allowed makes a new code.

To let a key in without the code, name its public key file:

    kakel -serve -relay https://relay.example.com/k/SECRET -allow laptop.pub

`-allow` takes several files, with commas between them.

Without `-relay`, kakel uses the relay marked default in its settings.
`-port 2222` listens on that port as well, on every network. A port
alone needs a key from `-allow`: the one-time code works only through a
relay, never on the port.

kakel ends cleanly on SIGTERM, SIGHUP and SIGINT, as a service manager
stops it.

### The server's windows

The ⋯ menu on the server's card in Machines lists the server's windows
under Open Window. Pick one, and the laptop opens a window arranged
like it: the same tabs, in the same order, with the same splits. The
window's title starts with the server's name, and a thin edge in the
card's colour runs round it.

The card itself lists the server's tabs under the server's windows. Each
window's row has a server icon, which says the server keeps it. Click
the row to open that window on the laptop, or to bring it to the front.

To rename a window of the server, right-click its row on the card, or
press F2 on it, and pick **Rename Window…**. Rename Window… in the window
that shows it on the laptop does the same. The name is the server's: every
kakel of yours sees it, and the server keeps it when kakel starts again.
Guests of a share never see a name you give a window. Both kakels need a
release that can rename windows. An older one on the server says so.

The palette (`Ctrl+Shift+K`) and the launcher list the windows of all
your other computers by name, also of one you are not connected to. kakel
remembers what each said it had when it was last connected. Pick a window
and kakel opens it here at once, connects, finds the window by its name
and shows it. If the server has no window of that name any more, kakel
says so and offers the windows it does have. If it can't connect, it says
why, and Retry tries again. A server's ⋯ menu lists its windows the same
way while it is not connected.

kakel remembers the windows of kakels saved in Machines and of those in
your network, until you remove them.

The two stay the same as you work:

- Move, split or reorder tabs on either side, and the other follows.
- A new tab opened in the window is made in the server's window.
- A second computer that opens the same window sees the same tabs.
- Closing the window on the laptop leaves the server's tabs as they are.
- Close Tab closes the tab on the server too, and ends its shell there.
  While a program runs in it, kakel asks first. Every computer showing
  the window sees the tab close.

Tabs can be dragged across the window's edge both ways. A server tab
dragged out to another window leaves the server's window, and its shell
keeps running. A laptop tab dragged in stays on the laptop: the server's
window does not get it.

Closing a server tab anywhere else, in an ordinary laptop window opened
from the card, leaves its shell running on the server.

This works only with a kakel you reach with your own key.

### Shells that outlive kakel

kakel -serve starts its shells through a small process of its own, the
holder (`kakel -hold`). When kakel -serve stops or restarts, the holder
keeps the shells running. When kakel starts again, it brings each one
back, with its screen and scrollback. Each comes back in the window and
the place it had: the same splits, the same tabs in the same order, and
the names you gave them. A shell that ended in the meantime shows as
ended.

kakel -serve keeps its windows in `hold/tabs.json`, and writes it as
they change. If kakel cannot read or write that file, it ends, and its
log says why. The shells stay with the holder.

The holder listens on a socket in kakel's private folder
(`~/.config/kakel/hold/` on Linux), which only you can open. It ends by
itself once it keeps no shell. Closing a tab ends its shell. To end them
all at once, stop the holder by the process ID in `hold/pid`.

When you update kakel and kakel -serve starts again as the new version,
the holder updates too. It runs the new kakel in its own place, and
keeps every shell with its screen and scrollback. The shells keep
running and do not notice. If the update fails, the holder keeps its
shells as they were, and kakel's log says why. A holder from before
version 2 of its protocol cannot update this way: it keeps running
beside the new kakel until its last shell ends.

The holder updates this way on Linux. On macOS it cannot yet, and keeps
running beside the new kakel in the same way.

This is on Linux and macOS. The desktop kakel still starts its shells
itself.

### Updating kakel on a server

`kakel -serve` doesn't look for updates itself. Run `install.sh` again,
as in the README, and restart kakel:

    systemctl --user restart kakel

Your shells keep running.

### As a systemd service

    kakel -serve -relay https://relay.example.com/k/SECRET -install

writes `~/.config/systemd/user/kakel.service`, which runs kakel with the
same options, and starts it, now and with the computer: it runs
`systemctl --user daemon-reload`, `enable kakel` and `restart kakel`.
When that fails, as with no user session to talk to, it says why and
prints the commands to type. It then watches the service for a few
seconds, and says why when it ended, from its log. With `-hub`, a port
in use is refused before anything is written, and so is a laptop or
desktop of a network, whose hub is in Settings › Network. With the
firewall ufw on, it prints the line that lets the others in. Keys named with `-allow` are let
in once, as the unit is written, and the unit leaves `-allow` out: a key
you take out later stays out. `-network-join` comes first: it prints four
words to pick on the computer that made the invite, and waits until this one is
let in. Only then is the unit written, without the spent invite. Refused, or
with the invite run out, it says so, installs nothing and leaves nothing
behind. With `-hub`, the hub's
line is printed there too.

`-install` again, over the unit it wrote before, changes only the options
given: the others stay as they were, and it names those it kept. So
`kakel -serve -install -hub-at robin-office.example.net` changes where the
hub is looked for, and the service still offers its ports and shows its
machines. To take an option away, give it empty, as `-show=`, `-relay=` or
`-offer-port=`, as 0 for a port, or as `-home=false` for one that is on or
off. `-hub=0` stops the hub, with its name and its TCP port. To write the
unit anew with only the options given, delete
`~/.config/systemd/user/kakel.service` first. A unit it can't read is left
as it is, and the install says so.

A `kakel.service` that you wrote yourself, or changed by hand, isn't
written over. The install moves it to `kakel.service.bak` beside it, says
so, and goes on. An older `.bak` stays: the next one is
`kakel.service.bak.1`, then `.bak.2`. systemd reads none of them. A unit
that kakel wrote, this version or an older one, is written over with no
`.bak`.

A user's services stop when the user logs out, unless logind keeps
them. When it doesn't, `-install` prints the one line to type after it
started the service. With `-network-join` it prints it before the wait too,
as something to do once the computer is in, since SSH may be closed by then:

    sudo loginctl enable-linger "$USER"

It is for Linux. On Windows, the hub runs in the desktop's kakel, which
stays in the tray. A restart of the unit stops kakel alone (`KillMode=process`),
so the holder and your shells go on. Read the link with `journalctl --user -u kakel`. The unit
holds the relay's secret, so only you can read it. The link in the journal
holds it too, and so does the one-time code: on a server where others
may read the journal, as members of `adm` can, start kakel by hand once
to claim it, or use `-allow`.

## Where kakel keeps its files

Kakel keeps its files where the operating system puts a program's.
Make a directory called `kakel-files` beside `kakel.exe` and it
keeps them there instead, so one machine can hold several copies with
files of their own. Settings › Files names every file and says how to
move them.

Kakel used to be called gridterm. On its first start it renames
gridterm's old directories: `gridterm` becomes `kakel`, and
`gridterm-files` becomes `kakel-files`.

## The file manager

The file manager is a pane, like a terminal: split it, put it in a tab,
or drag it to another window. Files on a server's card, or the Files
command, opens one beside the file manager in front; Files in a New
Window opens one in a window of its own. Files from the launcher or the
tray opens a new tab in the window you last worked in; Settings ›
General › Files open in can make it split beside the file manager
there, or open a window of its own. Opening a folder from Windows,
once kakel opens folders, opens a window with one. A window of file
managers alone opens where the last one was, and as big, as it closed.

kakel's menus are its menus. While a file manager is in front, its
lines join kakel's File, Edit and View menus, a Go menu comes after
View, and the lines for a terminal alone leave. Edit's Cut, Copy, Paste
and Select All act on the files, File › New File Manager Window opens
another in a window of its own, and Close Pane closes it. `Enter` opens,
`Backspace` or `Alt+Left` goes back, with the folder you left selected,
`Alt+Up` goes up, and `Ctrl+L` types a path. `Ctrl+C`, `Ctrl+X` and `Ctrl+V` copy, cut and paste, also
between machines, `F2` renames and `Delete` moves to the trash. `F5`
or `Ctrl+R` lists the folder again, even with the keyboard elsewhere
in the window.
`Ctrl+F` filters the folder, `Ctrl+P` finds a file, `Ctrl+1` and
`Ctrl+2` switch between details and icons, and `Space` views a file.
To pick files apart from each other with the keys, hold `Ctrl` and
move with the arrows, `Home` or `End`: an outline moves and the files selected stay selected. `Ctrl+Space` adds
the outlined file or takes it away, and `Space` adds it when it is not
selected yet.
The button beside the filter, or Go › Filter subfolders too, has the
filter look in every folder under this one; a Folder column then says
where each item sits, and Go to its folder on an item's menu goes
there.
`Ctrl+W` closes the pane. Keys with `Ctrl+Shift` stay kakel's, as
`Ctrl+Shift+D` to split and `Ctrl+Shift+C` to copy, except
`Ctrl+Shift+N`, a new folder. Copy path is on a file's menu.

Create zip… and Paste as zip… on the menus make a zip, and Extract…
unpacks a zip or a tar into a new folder beside it. Tick Protect with a
password to protect a new zip: what it holds is encrypted with AES-256,
which 7-Zip and WinZip open too, while the names of the files in it
stay readable. Extracting a zip a password protects, made by kakel,
7-Zip, WinZip or `zip -P`, asks for the password before it makes the
folder. The question offers your saved secrets, and can save the
password typed there once it has opened the zip, under the zip's name.
A secret with the zip's name opens it without asking.

The `+` at the end of the tabs opens a tab like the one in front: a
file manager at the same folder, or a terminal. Right-click it to pick
one.

`Space`, or View on a file's menu, shows the file over the window: a
picture large, code in its language's colours, Markdown rendered, and
anything else as its bytes in hex. `Space` or `Escape` closes it. The
preview beside the files colours code and renders Markdown too.
`Ctrl`+click a file's path in a terminal to view it the same way, at
the line a compiler named.
