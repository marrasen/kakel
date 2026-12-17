# Known gaps

What is not there yet, said plainly. The
[issues](https://github.com/marrasen/kakel/issues) are the working
list; this is the part worth knowing before you try to use kakel for
something.

- **A fallback glyph is always upright.** The system fonts consulted for
  runes the main font lacks are shared by every style, so CJK, braille
  and heavy box drawing stay regular even in bold or italic text.
- **Variable fonts render at their default instance.** gunim's text
  package sets no variation axes, so asking such a font for its bold
  weight gets the default one.
- **Blinking text** is parsed and ignored. The cursor blinks when a
  program asks; the text does not.
- **Emoji ZWJ sequences and flags** show only their first glyph; the
  rest of the cluster is dropped rather than stacked in one cell.
- **OSC 52 clipboard reads** are never answered: replying would let any
  program that can write to the terminal read the clipboard out.
- **Two kakels connected to each other have to be the same build.** What
  one says to the other uses SSH's own encoding, which is positional:
  there is no room for a field one end knows and the other does not. A
  kakel of another build is refused by name rather than half understood.
- **A remote forward cannot go through another kakel.** A tunnel or a
  SOCKS proxy to a machine beyond another kakel listens here, and works.
  A port that listens on the far machine needs a connection of this
  kakel's own to ask for it, so it is refused.
- **A window shared with a link shows its terminals, and one folder.**
  A Files pane on this computer shows the shared folder. A reader, a log,
  a settings pane, or a Files pane on a server or another kakel is a box
  with its kind on it. A guest opens no pane, moves none, and each link
  is for one guest. A share has one folder. The guest has no Trash, and
  nothing that runs a program on the host, as Open with. The page draws
  with the fonts kakel carries, whatever the host's is, and has the
  browser draw what they lack. Nothing is recorded.
- **A shared folder has limits.** On Windows it can't be renamed or
  moved while it is shared, as Windows renames no folder that is open.
  A download over 512 MB is refused in a browser that can neither show a
  dialog for saving nor run gunim's save worker, as it would hold the
  whole file in memory. A guest uploads files, not folders. All Files
  panes on a page share 48 MB of memory.
- **Only Windows marks the files a guest writes.** There they get the
  Mark of the Web. Linux and macOS add no mark, and macOS's quarantine
  is not set.
- **Part files can catch a host file of the same name.** What a guest's
  upload stopped short leaves is removed as the share ends, also where
  you rewrote it in place meanwhile. On Linux a new file of yours with
  exactly the name of a part file the guest removed could be removed
  too.
- **Some names a guest can't create.** Hidden or misleading characters,
  more than two marks on a letter, two spaces together, a space first or last, a dot last, and names not
  in NFC are refused, and so are emoji written with U+FE0F. A guest can
  still read and write a file of yours that already has such a name.
- **A file read slowly can be logged late.** One read slowly and never
  closed is in the Window Log only when the share, or its channel, ends.
  One closed as the connection drops may be logged as left open.
- **The Window Log can't tell a download from a look.** A guest's file
  manager reads files to preview them, and the host sees the same reads
  as for a file saved. Both are logged as read.
- **The sizes a guest sets are capped.** A guest can always make a
  terminal 160 by 50, and otherwise up to 3 times your pane each way,
  never past 400 by 200. A share's terminals have at most 200,000 cells
  between them, and those guests size keep at most twice the history of
  the window's own sizes. That is checked when the window reports a new
  layout. You take 3 sizes at once, then one a second for each pane and
  at most 4 a second for the share.
- **The guest's page is tested in Chrome alone.** The tests run it in
  headless Chrome. Firefox, Safari and real phones have not been tried
  with following, sizes or files. A hidden tab is tested as a page made
  to say it is hidden and draw nothing, as headless Chrome hides none.
- **A guest's page has a terminal's basics.** It follows no links, has
  no find, and lights the pane where kakel sounds a bell. It keeps at most
  2,000 lines of history in each terminal, less the more it shows, and
  up to 16 off the screen, for five minutes. Past 40 terminals on the screen,
  or 96 MB of them, the rest say so in their place. The whole of the
  host's screen is drawn to fit, so a wide one is small on a phone.
  Outside full screen a browser keeps Ctrl+W, Ctrl+T, Ctrl+N and Ctrl+Tab
  for itself, and Firefox and Safari keep some in it too. A guest who
  leaves while the connection is lost is gone from its page at once, and
  from the host's list when the time the share is kept is over, or with
  Until I stop when the host stops it.
- **Come back from another tab is only as safe as the guest's device.**
  The key, and the link's secret with it, are kept in the browser's
  lasting storage, where anyone with the device finds them. Every share
  through one relay has its page on the relay's own address, so any page
  that relay serves can read every key kept there. That is safe only
  because the relay takes only pages signed with kakel's release key:
  on a relay started with `-allow-unsigned` Come back is off. Turned off
  while the guest is away, the key stays in that storage until the
  guest's page next connects. Your kakel then lets no bookmark or
  home-screen icon in with it, but the page itself says where its key
  came from: somebody with the device who copies the key by hand, with
  the browser's developer tools, into a tab's own storage still gets in.
  Stop Sharing ends that for good. A
  tab opened from the home screen waits 35 minutes for a host that is
  not connected before it gives up, as it has not yet heard how long the
  share is kept. No screen reader
  reads the page (gunim #323), and its terminals have no name for one.
- **Whoever runs the relay could change the page a guest opens.** What
  passes between the guest's page and the host is encrypted from end to
  end, and the relay takes only a page signed with kakel's release key.
  But the guest's browser gets the page from the relay, and checks no
  signature.
- **On Linux, a kakel link shows its secret for a moment.** Open in
  kakel starts kakel with the kakel:// link, secret and all, on its
  command line. Other users of the computer can read a command line
  while that kakel runs, until it hands the link to the kakel already
  running. The link is used up once the guest joins.
- **macOS has no kakel:// links.** kakel registers them on Windows and
  Linux alone, and the guest's page offers Open in kakel there alone.
- **A guest's kakel must match the host's.** The host and a guest in
  kakel must speak the same version of the share's wire
  (`guest.Protocol`). Either end refuses another, and the guest's window
  offers Open in Browser in its place. A browser always gets the host's
  own page, so it always matches.
- **Open in kakel is untried in Firefox and Safari.** Its tests run in
  headless Chrome, and nobody has pressed it by hand in Firefox or
  Safari.
- **"Opened in kakel" is a guess.** A page can't know whether kakel took
  the link. It says Opened in kakel when it goes out of sight, Sent to
  kakel when it only lost focus for a moment, and kakel may not be
  installed when nothing happened in 2 seconds. Each keeps Join Here.
- **Open in kakel needs a current relay.** The page hands the link over
  in a frame, which the relay's page policy must allow
  (`frame-src 'self' kakel:`). Behind an older relay the frame is
  blocked, and the page always says kakel may not be installed.
- **A folder dropped on a guest's Files pane is not uploaded.** In a
  browser and in kakel's window alike, only files go up.
- **A guest's way back can be held up.** Somebody who has a share's
  address, without the secret after its #, can ask to join it again and
  again from several networks at once. They get no further than that, but
  a guest who lost the connection may have to wait its turn to come back.
- **An agent is handed a screen, not a session.** It reads what is on
  the pane and types into it, the way a person looking over your
  shoulder would. A shell with shell integration on tells it when a
  command finished, what it exited with, and where that command's output
  began, so it can read the output on its own. A shell without it leaves
  it watching for the prompt to come back, which is a guess. Clearing the
  screen stops the agent reading what was above it; the screen it took
  away goes into the history, so you can still scroll up to all of it.
- **The port an agent reaches is the machine's, not the session's.** A
  loopback port on Windows is reachable by every session on the machine,
  not only by the one that opened it. Nothing gets past it without the
  code, which is not guessable and which you give out yourself, and
  anything that does not say what it is at once is hung up on. But it is
  a port, and it is open while a share with an agent is on, and from
  when another of your kakels first offers this one a share until this
  one closes or leaves the network.
- **An agent on another kakel needs a kakel running there.** The agent
  reaches your panes through the kakel on its own computer, with
  Everything on. A computer with no kakel, or one outside your network,
  can't be ticked, and a server kakel can't share its own panes this
  way. With two kakels open there on the same settings, as a window
  beside `kakel -serve`, new agents find the one that turned an agent
  share on last.
- **Sixel and the Kitty graphics protocol** are not implemented. OSC
  1337 is the one this reads.
- **Only four megabytes of images travel with a screen.** A pane may
  hold sixty-four images of sixteen megabytes each, and a whole screen
  is sent every time a window starts watching. The images past the
  budget are left out, and the watcher sees the text with a gap. A
  image sent while somebody is already watching is not affected: the
  sequence carrying it is part of what the program said.
- **A path on a server is found one round trip late.** The machine is
  asked when the pointer first reaches the text, and the answer is what
  underlines it. Hold still for a moment and it lights up.
- **An OSC payload other than an image or a copy is capped at a
  kilobyte.** The parser keeps that much and throws the rest away. The
  sequences that carry an image (OSC 1337 and 1338) and a clipboard
  write (OSC 52) are read before it sees them, so they are whole. A
  copy may be up to four megabytes.
- **A command is split on spaces, with no quoting.** That goes for
  `-e` and for Run Command alike.
