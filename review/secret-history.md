# Secrets keep a history of earlier values

Issue #517, on the synced secrets of #473 and #474 (`secrets-versions.md`,
part 15 of `network-from-nothing-plan.md`) and the SSH keys of #516
(`ssh-keys-sync.md`). Rows 34 to 49 of `secrets-versions.md` say what each
case does with the history, and name its test.

## What the user sees

- **History…** in the row's ⋯ menu opens a page, as Recently deleted does:
  the item's earlier values, newest first. Each row says when it was replaced,
  on which computer, and which fields the change that replaced it changed
  (*Password changed*, *Name and notes changed, was named GitHub*, *User
  changed, was for robin*): the earlier user, name or notes where that is
  what changed. An SSH key locked anew, the same key, says *Passphrase
  changed*; another key says *Key and passphrase changed*. Each has **Show**,
  **Copy** and **Put Back**; a screen reader hears which row each belongs to.
- **What changed is noted as the change is made**, kept with the earlier
  value and synced with it: two changes made apart each say their own, as a
  row worked out from the one above it could say what neither changed.
  kakel's own renames are no change. Where it isn't known, as of a value
  kept before this, or the copy a split leaves (row 6), the row says nothing
  of it, and Show shows its notes and places as they were
  (`TestTwoChangesApartSayWhatEachChanged`, `TestKakelsOwnRenameIsntAChange`,
  `TestANewPassphraseIsntANewKey`).
- **History goes with the Secrets tab.** Back, the lock, the tab closed or
  moved to another window, and History opened again each clear the values
  shown. Copy answered after the lock copies nothing. An item removed while
  its History is open (maybe on another computer) closes it, with a notice
  that says so. An item kept on this computer only, or an SSH key joined
  with another copy of it, isn't removed: History follows it, into the item
  it went into, and says nothing. Another copy of the key, which may have
  another passphrase, is never followed (`TestATabMovedAwayTakesItsHistoryWithIt`,
  `TestHistoryFollowsKeepHere`, `TestHistoryOfAJoinedKeyFollowsTheKeyThatStays`,
  `TestHistoryOfARemovedCopyDoesntFollowAnotherPassphrase`).
- **Put Back is greyed**, with the reason, on an earlier passphrase of a key
  file that became an SSH key: a passphrase alone can't go back on a key.
- **Put Back** is a change too: what it replaces goes in the history.
- **Forget History…** asks first, and says that it can't be undone and that
  it clears the history on every computer (*Its earlier value goes…* for
  one). It forgets the values the question counted: where one came
  meanwhile, nothing is forgotten, and a notice asks again.
- Every field counts: kind, name, user, value, address, notes, places to
  sign in, and the key file. An SSH key's earlier value is its key and its
  passphrase together, and is put back together.
- All of it is kept until **Forget History**, or until the item is finally
  gone. It works with syncing off.

## In the vault file

Each item holds `history`, its earlier values, and `forgot`, the IDs of
those forgotten here. An earlier value has an ID of its own (8 random
bytes), when it was replaced, the computer it was replaced on, and the whole
item as it was then.

- **The vault makes it**, at each change the user makes: Put, PutDetails, a
  new passphrase, import with Replace, and Put Back. Only where something
  changed: an edit that changes nothing makes none.
- **No noise.** A settling, kakel's own renames (*GitHub (robin-laptop)*), a
  passphrase made an SSH key, two copies of one key joined, a move between
  the vault file and this computer's own: none makes one. JoinSameKeys joins
  the two histories.
- **File version.** A vault file whose items have any history is written as
  version 2, as for SSH keys: a released kakel reads version 1 only, so it
  refuses the file and drops nothing. So does `secrets-here.json`, which
  goes to version 2 then.

## In the sync: pages

The item's own record holds no history, so an edit never grows it and never
stops syncing for it. The history of record R is in records of their own,
*pages*: kind `secret`, sealed the same way, so every rule of waiting for a
key, junk, sealing again with a new key, a removed computer and the hub's
handling is the one items have.

- Page k of R has an ID made from R and k. It holds a set: earlier values,
  and *tombstones*, which are the ID of a forgotten one and nothing else.
- **A join is the union.** Two copies of R's pages become every value and
  tombstone in either. A tombstone wins over the value of its ID. Nothing in
  a page is dropped by a join: a value leaves only as its tombstone comes.
- **One set, one set of pages.** All of R's values and tombstones, sorted by
  time and then ID, fill page 0, then 1 and on, up to 176 KiB each. Two
  computers with the same set write the same pages, whatever order the
  copies came in. A page no longer needed is written empty.
- **Why pages.** A list on the version, which `secrets-versions.md` first
  suggested, holds three SSH keys, as a version is at most 192 KiB. A record
  for each value uses up the records: a network has 5,000 items, and a hub
  holds 20,000 records. A page holds some 500 passwords, or four SSH keys.

**Limits.** Pages don't count towards the 5,000 items. They may be at most
5,000, and 32 MiB in all, padded, as a hub holds 64 MiB: counted from what
the pages hold, so pages emptied of an item gone for good don't count. A
value that would go over that, or that can't fit in a page by itself, stays
in this computer's vault file. History says so, and the Window Log names the
item by its ID. The edit itself syncs as ever.

- **What stays here still has an ID out.** Its ID, time and computer go in
  the pages with no value, within 1 MiB and 8 pages more. Forget on another
  computer makes a tombstone of it, which reaches the value here; Remove
  keeps it in Recently deleted, and Restore brings it back. A join of the
  pages: a tombstone over a value, a value over an ID alone.
- **A step at a time.** One settling adds at most 2 MiB of new values; the
  rest waits in the file for the next, which the app's look starts after
  each sync. So computers that settle at once, each before it has the
  others' pages, go past 32 MiB together by at most 2 MiB each, and the
  next settling sees it all and adds no more. Nothing is lost.

## Forget History

It takes the values from the item and puts their IDs in `forgot`. The next
settling makes them tombstones in R's pages, and writes every page without
them.

- **A computer away for months** joins its copies with the tombstones, and
  shows none of the forgotten values. What it replaced while away has other
  IDs, so it is kept: a value replaced after, or apart from, the forgetting
  is never forgotten by it.
- **A hub that puts an old copy back**: each computer that holds the
  tombstones writes them over it, as row 3 does for an item.
- **Locked or off** at the time: it settles at its next unlock, as above.
- A tombstone stays for good, some 30 bytes, also once the item is finally
  gone: its marker keeps the tombstones of its pages, and only the values go.
- **By ID, everywhere.** An ID forgotten anywhere is forgotten wherever it
  is: in another record's pages (two items joined, an item of its own split
  off), and in pages a stop between the page and the record left with no
  record.
- **Never synced.** The IDs are kept in `forgot` all the same, as a first
  settling that stopped between its pages and its record sent them before
  the file knew. A file with only those, and no sync, is version 1 again.
- **A removed computer's copy** (row 28) adds its values by IDs not known
  here only, never its tombstones: a stolen laptop that was removed can't
  forget anything, nor change an earlier value.
- **Two values with one ID and other content.** IDs are 8 random bytes, or
  made from the version they come from, so only a member who forges them
  makes two: the first by its bytes is kept on every kakel, and the clash is
  logged by record, so nothing is dropped without a word.

## The rows

- **Rows 2, 3, 4**: the pages go with the record.
- **Row 5**, the same content apart: one version, and the history is the
  union.
- **Row 6**, apart with other content: the item that stays has the earlier
  values of both, and the other's value as an earlier value too, made on its
  computer. So its History holds both changes, on every computer. The item of
  its own starts with no history.
- **Rows 7 to 10**: the history stays while the item is in Recently deleted,
  and Restore brings it back, also the values that stayed on this computer:
  Remove keeps those in the file's sync state until Restore or the marker.
- **Row 11**, the marker: the values leave the pages, and the tombstones
  stay. Row 13, an item that comes back after it: the history the computer
  that brings it back holds in its file, less what was forgotten anywhere.
- **Row 49**, two SSH keys joined (`ssh-keys-sync.md`): the kept one has both
  histories; the other's record ends as a version marked joined, which
  names the record it went into (`into`). A computer that has the join from
  another follows `into`, and where that was joined again, its `into`, to
  the record the key lives on in, and gives it the earlier values its copy
  has only here, whatever its passphrase is by now: to that record's item in
  its vault file; to the item it keeps here that was that record, where they
  stay; to its Recently deleted entry, where it was removed, also here while
  it was kept here, so Restore brings them back; nowhere, where it is gone
  for good. Where that record isn't here yet, the copy keeps its mark and
  waits: it is never left an item with no mark, sent again as a key of its
  own.
- **Row 24**, the first time: the file's history goes into new pages. Two
  that are joined have both histories.
- **Row 27**, a backup of the vault file: its history joins the pages; what
  was forgotten since has its tombstone there. An item that never synced
  gets back the history the backup had. A network backup file is a hub that
  puts an old copy back.
- **Two computers that share one vault file** read the same IDs, and write
  the same pages.

## Kept on this computer only

The history of an item kept here is in `secrets-here.json` with it, and never
leaves the computer.

- **Keep on this computer only** moves the item with its history. The
  others keep the pages of the record it was, as they keep its copy. What
  it had forgotten as it was kept is forgotten in those pages too, by ID,
  where the tombstones hadn't gone yet. Forget History once it is kept does
  the same with the values from before it was kept, which the others hold
  too: their IDs go as tombstones, also where the item is removed after.
  What it made while kept never left, and is forgotten here only. The
  question says so: *Its 3 earlier values go from this computer, and those
  from before it was kept here from your other laptops and desktops too.*
- **Sync with my laptops and desktops**, for an item with a history, asks:
  *It has 3 earlier values, kept on this computer only.* The tick **Send its
  earlier values too** is off. Unticked, they are forgotten here, and the
  question says so: those from before it was kept are forgotten on the
  others too, by their IDs. Ticked, they go. What was forgotten while it was kept
  stays forgotten: its IDs go, and no value, so the record's pages of before
  it was kept don't bring it back.
- An item kept here is never in the vault file, nor are its earlier values,
  so no other computer that shares the file, no backup and no older kakel
  holds one (rows 42 and 43).

## Made from others

- **Import** with Replace makes an earlier value of what it replaces. A new
  item has none.
- **The export** (CSV) has no history. Where any item has one, the dialog
  says: *Earlier values under History aren't exported.*
- **Resealing** after a new secrets key: pages are records of kind `secret`,
  sealed again with the newest as items are (row 15).
- **AdoptKeyFiles** keeps the passphrase's history on the SSH key it becomes.
  An earlier passphrase can be shown and copied, but not put back on a key.
- **A first join of a filled vault** is row 24.

## After a computer is removed

The list of what it could read says that it could read their earlier values
too.

## Agents

No tool of kakel's MCP server reads a secret from the vault, and History adds
none. kakel doesn't hide saved values in the screens it gives agents today,
for a value only reaches a screen where something typed it there. An earlier
value is no different, so nothing is added for it.

## Logs

No value, name or earlier value is logged. A page is named by its record ID,
and an item by its ID.

## Tests

Each row of `secrets-versions.md` names its test. `TestSecretsPlayWithHistory`
plays edits, Put Back, Forget History, removals, computers away, locked, and
stopped at each write, in any order, and checks at the end that no value the
user typed is lost unless it was forgotten or removed, that a forgotten value
never comes back, that a value kept here never leaves, and that all computers
end the same.
