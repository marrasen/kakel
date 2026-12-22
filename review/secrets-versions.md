# Synced secrets: the table of versions

This is issue #473, part 15 of `network-from-nothing-plan.md` ("Syncing
secrets"). It says what a kakel does with each copy of a synced password or
note that comes to it. The code follows it: `network/secretrecord.go` (the
record), `network/secretrules.go` (the rules below, in one function),
`netmember/secretrecords.go` (the vault file and the store), and the kind
`secret` in `netmember/sync.go`. Each row has a test in
`network/secretrules_test.go` or `netmember/secretrecords_test.go`, named in
the last column.

Three rules come before the table:

- **Nothing is overwritten or dropped.** Two different copies are both kept.
  Only a click on Remove deletes, and what it deletes stays 30 days in
  Recently deleted.
- **A locked kakel settles nothing.** It keeps what comes beside the last
  good copy, and decides at the next unlock.
- **The vault file is the truth on this computer.** What the user typed is in
  the file before anything is sent.

## A version

Each synced item is one record of kind `secret`, with a random ID. Inside the
network's seal, its body is sealed again with the secrets key. Inside that are:

| Field | What it is |
|---|---|
| `v` | the version's own ID, 16 random bytes |
| `line` | the IDs of the versions it was made from, newest first, the last 64 |
| `by`, `from` | the kakel that made it, by ID, and its name then |
| `at` | when it was made (Unix ms) |
| `gone`, `goneAt` | a click on Remove made it, and when |
| `item` | kind, name, user, value, address, notes, places to sign in, made, changed. Empty in a *marker* |

Fields a kakel doesn't know are kept as they came, in the version and in the
item, and go on with every copy it makes. Two names are taken already:

- `history` on the version: the earlier values of #517.
- `key` on the item: the private key file of an SSH key item (#516), whose
  passphrase is its `value`. An item of a kind this kakel doesn't know is kept
  in the store and passed on, and never put in the vault file.

**Fields a kakel doesn't know, joined.** Where two versions become one (rows 4,
5 and 6), every kakel joins the fields it doesn't know on the version the same
way, so a newer kakel's fields never need a change of these rules:

- A field on one side only is kept.
- A field on both, where both are lists, is every member of either, each once,
  in the order of their bytes: a set, the union of both sides.
- A field on both otherwise is the later version's (by `at`, then by ID).

So a newer kakel puts what has to survive a join in a list of members that each
stand alone. #517 keeps `history` as a list of earlier versions, each with its
own ID, time and computer, and shows them sorted by time: two changes made apart
then have both histories, on every kakel, also one that doesn't know `history`.
It keeps the list small enough that a version fits; one that doesn't fit is
never written, and its copies wait (row 19). The fields of the item take part in
"same content", so two items that differ there are both kept, never joined.

The secrets box is bound to the network, the record's ID, the secrets epoch and
its purpose. It is padded to 256 bytes, 1, 4, 16 or 64 KiB, and then to the
next 64 KiB. A note is synced up to 60 KiB, a larger one stays here.

**Same content** means the same kind, name, user, value, address, notes,
places to sign in, fields not known, and whether it is gone. Not the ID, the
line, who made it, or when.

**A is on B** when B's ID is in A's line: A was made from B, or from one made
from B. **Apart** is when neither is on the other and their IDs differ.

## What arrives, and what is done

*Held* is the copy this kakel settled last, the last good copy. *Arrives* is a
copy a hub offers, or the one this kakel makes from an edit in its vault file.

| # | What the kakel holds | What arrives | What it does | Test |
|---|---|---|---|---|
| 1 | nothing | a version that opens | takes it, and puts the item in the vault file | `TestSecretRuleNew` |
| 2 | A | B, on A | takes B | `TestSecretRuleOnHeld` |
| 3 | B | A, which B is on | keeps B, and writes B over A on the hub, so an old one put back by a thief doesn't wait there for the next one to join | `TestSecretRuleOld` |
| 4 | A | A again, the same ID and content | nothing, or takes the copy sealed with the newer secrets key | `TestSecretRuleSame` |
| 5 | A | B, apart, with the same content | one version: its ID is made from the two, the lines joined | `TestSecretRuleSameContent` |
| 6 | A | B, apart, both items, different content | both kept. The later (by `at`, then by ID) stays. The other becomes an item of its own, named after the computer that made it: *GitHub (robin-laptop)*, the name cut where it would be over 1024 bytes. The ID of the one that stays is made from the two. The new record's ID is made from the record's and what the item says, so two kakels that keep the same make one record, whichever way they settled; its version's ID is made from that and the other's, so an old copy of it is known as old. The item of its own goes in the store before the one that stays, whose line names the version it keeps: a stop between the two leaves that version beside, and the next settling makes the same two again | `TestSecretRuleApart`, `TestThreeEditsApartKeepEachOnce`, `TestSettledOneAtATimeTheyMeet`, `TestAStopWhileTwoMadeApartAreSettledLosesNothing` |
| 7 | A | a deletion on A | deleted: the item leaves the vault file and is in Recently deleted | `TestSecretRuleDeleted` |
| 8 | A | a deletion apart from A | the item stays, its line joined with the deletion's. Where the deletion held other content than A, that content is in Recently deleted as an item of its own | `TestSecretRuleDeletedApart` |
| 9 | a deletion | an item apart from it | the item comes back, as in 8 | `TestSecretRuleComesBack` |
| 10 | a deletion | a deletion apart, other content | both in Recently deleted, as in 6 | `TestSecretRuleTwoDeletions` |
| 11 | a deletion this kakel has counted 30 days | (nothing) | a *marker* on it: gone, with no item. Its ID is made from the deletion's, so two kakels make one. The 30 days are counted by each kakel, by its own clock, from when it first saw the deletion, never from the time the deletion says: a clock behind, or a forged time, can't make one go early. A jump of the clock counts at most 7 days, and one back counts nothing, so a clock set right keeps it longer, never shorter | `TestSecretRuleMarker`, `TestAfterThirtyDaysAMarker`, `TestARemoveWithTheClockBehindIsInRecentlyDeleted` |
| 12 | a marker | an old version it is on | keeps the marker, and writes it over on the hub (as 3). A laptop away for a year doesn't bring it back | `TestSecretRuleMarkerStays` |
| 13 | a marker | an item apart from it | the item comes back (as 9) | `TestSecretRuleMarkerApart` |
| 14 | anything | one sealed with a secrets key newer than those held | waits beside, untouched, until the key comes. Nothing is written. One above every key the roster has waits only until a sync takes all the roster versions the hub has, after the copy came: then no such key is, and it is junk (16). A copy pulled after the sync took the roster, and above it, is not junk yet: another kakel may have made a new key meanwhile. The sync takes the roster again, and looks again; where it can't, the copy waits, and the next sync tells. While it waits it doesn't count towards the 5,000 records | `TestSecretsWaitForTheKey`, `TestAFakeEpochDoesNotFreezeAnItem`, `TestANewSecretsKeyWhileSyncingIsNotJunk`, `TestANewKeyAndRemovalWhileSyncingIsNotJunk`, `TestAFakeEpochWhileSyncingIsStillJunk` |
| 15 | anything | one sealed with an earlier secrets key, by a kakel still in the network | opened with the old key, which is kept for this, and sealed again with the newest | `TestSecretsSealedAgain` |
| 16 | anything | one that doesn't open with a key that is held, one sealed with a key above every one the roster has once a roster taken after the copy came is current, or a network deletion of a secret (no sealed one) | not taken, logged by its ID alone, and written over with the copy held | `TestSecretsJunkIsWrittenOver`, `TestAFakeEpochDoesNotFreezeAnItem`, `TestAFakeEpochWhileSyncingIsStillJunk` |
| 17 | A | the same ID with other content (a forged ID) | taken as apart (6): both kept | `TestSecretRuleForgedID` |
| 18 | A, or nothing | several at once | settled one at a time, the held among them, all by `at`, then ID, then all they say. So the same versions settle the same, whichever is held and in whatever order they came | `TestSecretRuleThreeApart`, `TestThreeApartSettleTheSameWithAnyHeld`, `TestEveryHeldAndOrderSettleTheSame` |
| 19 | (locked) | anything | kept beside the held copy, at most 32 a record, the lowest revisions going first. Nothing is settled or written | `TestALockedKakelSettlesNothing` |
| 28 | anything | one written by a kakel removed from the network since | opened with the roster version that still listed it. Where that kakel's last head held here names it, it was written while that kakel was in: taken as any other. Else it is kept as an item of its own, named after that kakel as the network called it, and never takes the place of another: a removed kakel's key, stolen, still signs. A sync keeps such a copy beside also over a copy held, and a removal doesn't take over a record with one waiting | `TestAnEditOfARemovedComputerIsKept` |

The line is what tells an old copy from one made apart: a hub keeps only the
newest copy, so one that was away misses those between. A version that fell off
the line, more than 64 back, counts as made apart. That gives a copy too many,
and never a loss.

When the outcome is a copy that is not on the hub yet, it is sealed with the
newest secrets key, signed by this kakel, and goes up one revision above the
highest copy seen. When it is one that arrived, sealed with the newest key, it
is taken as it is, and nothing is sent.

## The vault file

The file is the truth on each computer. The app saves an edit to the file, and
then this kakel settles (`Member.SettleSecrets`). That runs at each unlock,
after each sync while the store is open, and after each edit.

What was synced is kept in the file too, sealed with the rest, by network and by
device, as two computers may share one file: for each item, its record, the
version it was last the same as and what that one was made from. With that the
file and the store are compared.

**One file, one record per item.** Two computers may share one file: on Windows
the vault is in the roaming profile and the network's folder in the local one,
so a roaming profile does exactly that. A computer let in again after a removal
is a new device too, with the marks of the device it was still in the file.
Each device reads the marks of the others of the same network, and:

- An item it doesn't mark, that another device marks as a record it doesn't
  mark yet, is that record here too: it takes that mark, never makes a new
  record that the other's comes back beside. Of several, the mark the item is
  as now goes first, then one on a version the store has. A version the store
  lacks yet is made again from what the file says (row 25), and is the same
  version as the other's when that comes.
- An item that another device of the network marks as a record this one has
  in the file as another item, or keeps out of it (a kept item removed here),
  is that device's: it isn't made a record here, which that device would put
  in the file as another item, turn after turn. A device that has left the
  network keeps nothing so.
- Where this device and another of the network mark one item as two records,
  as a file put back or Keep here on one of them may leave it, the device with
  the lower ID keeps its mark and the other drops its own; the item then takes
  the other's mark where it can, and the record it was goes in the file as
  any record not in it.
- Where its own mark is on a version that another's mark on the same item is
  on, and the item is as the other's says, the item is that newer version: no
  edit made here.
- An item it marks that is gone without a click is first looked for under
  another ID (row 22): one that another device marks as the record, then one
  just as the mark knew it.
- Keep on this computer only is in the file, so it is on both. Let sync on one
  says so in its mark (`let`), and the other lets the item go too, as it does
  where the other synced the item as it is on the version it was kept at
  (`TestLettingAnItemSyncOnOneComputerOfASharedFileLetsItGoOnTheOther`).

So a shared file settles to one item per record, and stays there
(`TestTwoComputersSharingAFileKeepOneItemPerRecord`, and odd seeds of
`TestNoValueKeptHereGoesToAnotherComputer`, where the third shares the
laptop's file).

| # | The vault file | The store | What is done | Test |
|---|---|---|---|---|
| 20 | an item, as its version | that version, or one on it | the newest goes in the file | `TestSecretsEditGoesUp` |
| 21 | an item changed since its version | any | an edit: a new version on that one, settled as an arrival. Where the store has a version made from this file that the file doesn't say yet (the user saved again while it was settled, or a stop came between the store and the file), the edit is on that one: two saves on one computer are one edit after another, never two made apart. This kakel notes such a version in its store before the store has it, with the file's count of saves, and forgets it once the file says so; a file with fewer saves is an older copy, as row 27 | `TestSecretsEditGoesUp`, `TestTypedTwiceWhileSettlingIsOneItem`, `TestAStopBetweenTheStoreAndTheFileThenAnEdit` |
| 22 | an item gone without a click | not gone | **put back**. An item missing from a file is never taken for deleted. Where the item is in the file under another ID, as another program wrote it anew, the mark moves to that item instead: one another device of the network marks as the record, or one just as the mark knew it | `TestAMissingItemIsPutBack`, `TestTwoComputersSharingAFileKeepOneItemPerRecord` |
| 23 | Remove was clicked | any | a deletion on the version it was, settled as an arrival | `TestSecretsRemoveAndRestore` |
| 24 | an item never synced, of a kind that syncs | none | a new record. One equal in every field but places to sign in to a record not in the file becomes one with it (the places put together): the first time this computer syncs, and later too, where the file lost its marks or the record came only now; after the first time, never one this kakel keeps out of the file (rows 26 and 29). The first time, one with a name already there but other content is named after this computer. While a record of the network can't be read here yet, no new record is made: its copies wait for a secrets key (row 14), or the hub holds them sealed with a data key from before this kakel was let in, which it doesn't get, until a kakel that has it seals them again with the newest. The sync notes those (`secrets-unread.json` in the store), for 7 days at most, as a copy a thief put there never opens. So a computer let in after a removal doesn't make each of its items a record that the network's comes back beside | `TestTheFirstTimeBothHaveSome`, `TestAComputerLetInAgainAndAgainKeepsOneOfEachItem`, `TestAComputerLetInAgainWithNoMarksWaitsForWhatItCantReadYet` |
| 25 | a version the store lacks (it stopped between) | not there | the version is made again from what the file says, so a crash between the file and the store loses nothing | `TestAStopMidSaveLosesNothing` |
| 26 | Keep on this computer only | synced | stays here alone. Asked whether the others keep it: either nothing more goes up (they keep theirs), or a deletion goes up first. Remove on it later takes it from this computer alone: nothing is sent, the others keep theirs, and their copy isn't put in the file here as another item. Their copy is in Recently deleted here for 30 days, and RestoreSecret puts it in the file, synced | `TestKeptHere`, `TestRemovingAKeptItemLeavesTheOthersTheirs`, `TestTheOthersCopyOfARemovedKeptItemCanBeRestored` |
| 29 | an item this kakel keeps here, without Keep on this computer only: an older kakel saved the file without its marks, another program wrote it, syncing was turned off and on, or an older copy was put back | any | still kept here: the file says so again, its mark is made again, and nothing of it is sent. Never row 24, also where the item was renamed or changed meanwhile. What this kakel noted decides, not the file: only `LetSecretSync` lets an item go, and after `RemoveSecret` it is known by its ID alone. A kept item known by its ID is the record its note says: a mark an older copy of the file has on it for another record goes, so that record isn't hidden behind it (`TestABackupDoesntHideAValueBehindAKeptItem`). The item is known by its ID in the file; else by its mark, as the record the kept item was (an older copy may have it under another ID); else, for an item with no mark, by a hash of its value and notes, now or before, keyed with this computer's vault key (and its name, hashed so too). Each match is tried for every item before a weaker one: by ID or mark, by name and value now, by value now, by name and an earlier value, by an earlier value; so an item with a value the kept one had before (the others' copy, or one the user made) never takes the place of the one with its value now. A note is never dropped as another item is taken for it. Taken by a value, it moves to that item, with the ID it was known by among the IDs the item had before (the last 64), by which it is known as by its own: the kept one may come back as that ID from another copy of the file, and one kept item has one note, so nothing piles up as the file is written anew again and again (`TestAKeptItemWrittenAnewAgainAndAgainHasOneNote`). Taken by a record, that item gets a note of its own, and the first stays as it was. **A value typed here is never hidden.** Where the record a kept item's mark, or a removed one's note, names has a newer version made on this computer than the one they say, the user typed it here in a synced item since (a backup put the kept item back over it): that version goes in the file as a synced item of its own, beside the kept one, which loses the mark. The others' changes stay theirs (`Behind`, below) (`TestAValueTypedHereIsNeverHiddenBehindAKeptItem`) | `TestAKeptItemStaysHereWhenAnOlderKakelSaves`, `TestAKeptItemTheOthersRemovedStaysHereWhenAnOlderKakelSaves`, `TestAKeptItemStaysHereInTheNextNetwork`, `TestNoValueKeptHereLeavesWhenTheComputerJoinsAgain`, `TestABackupFromBeforeKeepHereKeepsItHere`, `TestAKeptItemWrittenAnewByAnotherProgramStaysHere`, `TestAKeptItemStaysHereWhenSyncingStopsAndStartsAgain`, `TestAKeptItemIsLetGoOnlyByLetSecretSync`, `TestAKeptItemsNoteStaysWhenTheOthersCopyComesBack`, `TestLettingGoTheOthersCopyKeepsTheKeptOneHere`, `TestABackupOfAKeptItemRemovedSinceKeepsItHere`, `TestOfTwoItemsWithOneValueTheOneWithTheKeptOnesNameStaysHere`, `TestAnItemWithTheKeptOnesEarlierValueDoesntTakeItsPlace`, `TestAKeptItemStaysHereAfterLeavingAndJoiningAgain`, `TestNoValueKeptHereGoesToAnotherComputer` |
| 27 | an older copy of the file (a backup) | newer versions | the file's items are on older versions, so the newer are taken. What was changed in the backup and not sent is an edit made apart: both kept | `TestABackupIsPutBack` |

The store's copy goes first, and then the file. A stop between the two leaves
the file a step behind the store, which the next settle puts right (row 20). The
user's own edit was in the file before either. A stop at any write of a settling, or of
a click, along the rows that write more than one record, loses no value on any
computer (`TestAStopAtAnyWriteLosesNothing`, and for items kept here
`TestAStopAtAnyWriteOfAKeptItemLosesNothing`).

Within the store the copy held is written before the outbox. A stop between the
two leaves the outbox with an older edit of this kakel's: where the hub holds a
copy that was settled here, and the copy held is this kakel's and newer, the
next sync sends the copy held in that edit's place, and takes the older edits
out once the hub holds it. An edit of a secret never goes over the hub's copy by
the clock, also where a head says the hub holds the record back.

A file with synced items has version 2, so an older kakel refuses it, as it
does today for a newer file, and drops nothing.

An older kakel that had the file open before it had version 2 may save it once
more, as version 1, without the marks (and without *Keep on this computer only*,
which it doesn't know either). That costs at most an item kept twice: with no
marks it is the first time again (row 24). Items equal in every field are one
again, a changed one is kept beside the synced one, named after this computer,
and a synced one missing from the file is put back. No value is lost
(`TestAnOlderKakelThatDropsTheMarksLosesNothing`).

An item kept here is never sent that way (row 29). So that a file can't lose it,
this kakel notes each item kept here for itself too (`secrets-kept-here.json`):
its ID in the file, the record it was and its mark, and the keyed hashes of row
29: of its value and notes, the last 16 it had, and of its name. Nothing in it
names a secret, and the hashes say nothing without the vault key. It is kept
beside the network's folder, not in it, as it is this computer's own: leaving
the network and joining it again keeps it, so an older kakel that saves the
file before the first settling after the join doesn't send a kept item. The
rest of what this kakel notes of the synced secrets is in its store
(`secrets-notes.json`), and goes with the network's folder. The file's
flag only shows it: a file can't let an item go, as the count of saves can't
tell an older copy (one put back starts its count where it was). So the page
lets one go with `LetSecretSync`, which forgets its note, and makes the other
notes forget the record it is and its value now, so that it isn't taken for one
of them.

A note stays while its item is out of the file: a backup, or a file an older
kakel saved, may bring the item back, by its ID, its mark or its value. Where
another item is taken for it meanwhile (the others' copy of its record comes
back as an item, from a backup from before it was made), that item is kept here
from the settling that puts it in the file, so the user never types in it as a
synced one; it is noted as well, and the first note stays as it was
(`TestAKeptItemsNoteStaysWhenTheOthersCopyComesBack`). Each note is taken by
one item in a settling, the strongest match first (row 29).

An item removed while kept here (`RemoveSecret`, also one with no mark, as the
others removed theirs) goes from this computer alone: its mark goes with it,
never marked removed, so nothing is sent and the others keep what they have
(row 26). Where it had a mark, the record it was is noted, and when, so that the
others' copy isn't put in the file here as another item, and is in Recently
deleted here meanwhile. That is noted before the file is written: a stop
between leaves the item in the file, kept here as it was, never the others'
copy put back as the kept one. It is noted by its ID alone
from then on: a new item with
its value syncs (`TestRemovingAKeptItemTheOthersRemovedForgetsIt`), and a
backup that has that very item keeps it here
(`TestABackupOfAKeptItemRemovedSinceKeepsItHere`). One removed while syncing is
off, or taken out of the file by another program, is not forgotten: a new item
with its value and notes is kept here, and where the others' copy of it comes
back, that copy is kept here too: the safe way. The page shows the flag, and
`LetSecretSync` lets such an item go.

Notes that don't read are read as far as they do: each part, and each item's
note, on its own, in either file. What doesn't read is logged by its ID alone, and an item
whose note is lost stays here while the vault file says so
(`TestNotesThatPartlyDontReadKeepTheRest`). Notes that don't read at all are
logged, and start anew: an item kept here that the file no longer says so of,
as an older kakel saved it, then syncs. Nothing else in the store says it was
kept here.

## What is never synced

Passphrases, items that open a key file (`File` set), admin keys, carried keys,
phone keys and the vault key stay on their computer. So does an item kept here,
a note over 60 KiB, and any past the 5,000th record.

So does an item the record can't hold: no name, a name or a place to sign in
over 1024 bytes, an empty place to sign in, text that isn't UTF-8, or one too
large in all. Each item is checked with the record's own checks, with the
longest line and computer name, before it is synced, also after an edit of a
synced one; one that fails stays on this computer only, and the rest syncs. It
is logged once, by its ID in the vault file and why, never its name. The app
asks with `netmember.WhyNotSynced`, and each settling's report lists them
(`SecretsReport.Out`), for #474 to show (`TestAnItemTooLongStaysHereAndTheRestSync`).
One that was synced, and that the others changed since it stayed here, is
`Behind` there, and logged once so: the synced copy isn't in the vault file, and
the user can tell why it doesn't change here (`TestAnItemThatStaysHereSaysTheOthersChangedIt`).
A change made on this computer is never behind a kept item: it goes in the file
beside it (row 29).
A settled version, or an item of its own, that can't be written is never
written: the copies it came from wait beside, and nothing stops the rest.

## What is never logged

No value, and no name. A copy that won't open, a clash or a split is logged by
the record's ID alone.

## What the hub learns

How many there are, their padded sizes, and when each changes.
