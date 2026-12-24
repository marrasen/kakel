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
item, and go on with every copy it makes. Three names are taken already:

- `of`, `page` and `history` on the version: a *page* of the earlier values of
  #517, which is a record of its own (rows 34 to 49, `secret-history.md`).
- `key` on the item: the private key file of an SSH key item (#516), as it is
  on disk, still locked, whose passphrase is its `value`: one value, which a
  change replaces whole (review/ssh-keys-sync.md). An item of kind `ssh-key`
  has a key of 1 byte to 32 KiB, or the record is refused (row 16). An item of
  a kind this kakel doesn't know is kept in the store and passed on, and never
  put in the vault file.

**Fields a kakel doesn't know, joined.** Where two versions become one (rows 4,
5 and 6), every kakel joins the fields it doesn't know on the version the same
way, so a newer kakel's fields never need a change of these rules:

- A field on one side only is kept.
- A field on both, where both are lists, is every member of either, each once,
  in the order of their bytes: a set, the union of both sides.
- A field on both otherwise is the later version's (by `at`, then by ID).

So a newer kakel puts what has to survive a join in a list of members that each
stand alone. #517 first meant to keep the earlier values so, as `history` on the
version. A version is at most 192 KiB, and that holds three SSH keys: the
history is in pages of its own instead (`secret-history.md`), and the item's
record never holds it. The fields of the item take part in "same content", so
two items that differ there are both kept, never joined.

The secrets box is bound to the network, the record's ID, the secrets epoch and
its purpose. It is padded to 256 bytes, 1, 4, 16 or 64 KiB, and then to the
next 64 KiB. A note is synced up to 60 KiB, a larger one stays here.

**Same content** means the same kind, name, user, value, key, address, notes,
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
  in the file as another item, or keeps out of it (the record an item kept on
  this computer only was, or one removed so), is that device's: it isn't made a record here, which that device would put
  in the file as another item, turn after turn. A device that has left the
  network keeps nothing so.
- Where this device and another of the network mark one item as two records,
  as a file put back may leave it, the device with
  the lower ID keeps its mark and the other drops its own; the item then takes
  the other's mark where it can, and the record it was goes in the file as
  any record not in it.
- Where its own mark is on a version that another's mark on the same item is
  on, and the item is as the other's says, the item is that newer version: no
  edit made here.
- An item it marks that is gone without a click is first looked for under
  another ID (row 22): one that another device marks as the record, then one
  just as the mark knew it.
- An item kept on this computer only isn't in the file at all, but in each
  computer's own file beside it (below). Keep here on one takes the item out
  of the shared file; the other is one of the others, and puts its synced
  copy back (row 22) and keeps syncing it. So the one that keeps it shows
  both: its kept item, and the others' copy, which it can edit or remove as
  any synced item, and which Remove there takes from every computer
  (`TestKeepOnOneComputerOfASharedFile`,
  `TestKeepThenRemoveOnOneComputerOfASharedFile`).

So a shared file settles to one item per record, and stays there
(`TestTwoComputersSharingAFileKeepOneItemPerRecord`, and odd seeds of
`TestNoValueKeptHereGoesToAnotherComputer`, where the third shares the
laptop's file).

| # | The vault file | The store | What is done | Test |
|---|---|---|---|---|
| 20 | an item, as its version | that version, or one on it | the newest goes in the file | `TestSecretsEditGoesUp` |
| 21 | an item changed since its version | any | an edit: a new version on that one, settled as an arrival. Where the store has a version made from this file that the file doesn't say yet (the user saved again while it was settled, or a stop came between the store and the file), the edit is on that one: two saves on one computer are one edit after another, never two made apart. This kakel notes such a version in its store before the store has it, with the file's count of saves, and forgets it once the file says so. For an item synced for the first time it notes the item too, as the file has no mark on it yet: an edit in between is of the record just made, and no second item with the earlier value comes; a file with fewer saves is an older copy, as row 27 | `TestSecretsEditGoesUp`, `TestTypedTwiceWhileSettlingIsOneItem`, `TestAStopBetweenTheStoreAndTheFileThenAnEdit`, `TestTypedAgainWhileANewItemIsFirstSettledIsOneItem`, `TestAStopWhileANewItemIsFirstSettledThenAnEdit` |
| 22 | an item gone without a click | not gone | **put back**. An item missing from a file is never taken for deleted. Where the item is in the file under another ID, as another program wrote it anew, the mark moves to that item instead: one another device of the network marks as the record, or one just as the mark knew it | `TestAMissingItemIsPutBack`, `TestTwoComputersSharingAFileKeepOneItemPerRecord` |
| 23 | Remove was clicked | any | a deletion on the version it was, settled as an arrival | `TestSecretsRemoveAndRestore` |
| 24 | an item never synced, of a kind that syncs | none | a new record. One equal in every field but places to sign in to a record not in the file becomes one with it (the places put together): the first time this computer syncs, and later too, where the file lost its marks or the record came only now; after the first time, never a record this kakel keeps out of the file (row 26). The first time, one with a name already there but other content is named after this computer. While a record of the network can't be read here yet, no new record is made: its copies wait for a secrets key (row 14), or the hub holds them sealed with a data key from before this kakel was let in, which it doesn't get, until a kakel that has it seals them again with the newest. The sync notes those (`secrets-unread.json` in the store), for 7 days at most, as a copy a thief put there never opens. So a computer let in after a removal doesn't make each of its items a record that the network's comes back beside | `TestTheFirstTimeBothHaveSome`, `TestAComputerLetInAgainAndAgainKeepsOneOfEachItem`, `TestAComputerLetInAgainWithNoMarksWaitsForWhatItCantReadYet` |
| 25 | a version the store lacks (it stopped between) | not there | the version is made again from what the file says, so a crash between the file and the store loses nothing | `TestAStopMidSaveLosesNothing` |
| 26 | Keep on this computer only | synced | the item moves out of the vault file into this computer's own file (below), under a new ID, so no copy of the vault file ever has it. Asked whether the others keep it: either this computer's mark on it goes and nothing more goes up (they keep theirs), or a deletion goes up first, as by Remove. The record it was isn't put in the file here again while it is kept, nor after Remove of the kept item: the others' copy of it is in Recently deleted here for 30 days, and RestoreSecret puts it in the file, synced. **A value typed here is never hidden**: where the store has a version of that record made on this computer since (a backup put the synced item back, and the user typed in it), it goes in the file as any synced item, beside the kept one. Remove of a kept item takes it from this computer's file alone, and sends nothing. `LetSecretSync` moves it back into the vault file, as it is: the record it was, as an edit of the version it was kept at, where that record is of this network and no item in the file is it already; else a new item | `TestKeptHere`, `TestRemovingAKeptItemLeavesTheOthersTheirs`, `TestTheOthersCopyOfARemovedKeptItemCanBeRestored`, `TestAValueTypedHereIsNeverHiddenBehindAKeptItem`, `TestABackupDoesntHideAValueBehindAKeptItem`, `TestAKeptItemIsLetGoOnlyByLetSecretSync`, `TestANewItemWithARemovedKeptOnesValueSyncs` |
| 29 | an older kakel saved the file without its marks, another program wrote it, syncing was turned off and on, or an older copy was put back | any | as for any synced item (rows 22, 24, 27). Nothing of an item kept here is in the vault file to lose or send. A backup from before Keep here has the synced item: it is the record it was, which stays out of the file here (row 26); typed in, it is a value typed here, and syncs | `TestAKeptItemStaysHereWhenAnOlderKakelSaves`, `TestAKeptItemTheOthersRemovedStaysHereWhenAnOlderKakelSaves`, `TestAKeptItemStaysHereInTheNextNetwork`, `TestNoValueKeptHereLeavesWhenTheComputerJoinsAgain`, `TestABackupFromBeforeKeepHereBringsTheSyncedOneBackBeside`, `TestABackupPutBackDoesntBringTheKeptRecordIn`, `TestABackupAfterAKeptItemWasRemovedBringsNothingBack`, `TestAKeptItemWrittenAnewByAnotherProgramStaysHere`, `TestAKeptItemWrittenAnewAgainAndAgainPilesNothingUp`, `TestAKeptItemStaysHereWhenSyncingStopsAndStartsAgain`, `TestRemoveRightAfterAnOlderSaveLeavesTheOthersTheirs`, `TestAKeptItemStaysHereAfterLeavingAndJoiningAgain`, `TestNoValueKeptHereGoesToAnotherComputer` |
| 27 | an older copy of the file (a backup) | newer versions | the file's items are on older versions, so the newer are taken. What was changed in the backup and not sent is an edit made apart: both kept | `TestABackupIsPutBack` |
| 30 | an SSH key, its file and passphrase, new here | none | a new record, as row 24, with the file byte for byte in `key`: every other computer has the one item, signs in with it from memory while its secrets are open, and writes no file | `TestAnSSHKeySyncsWithItsPassphrase`, `TestAnSSHKeyAddedOnOneComputerSignsInFromAnotherWithNoFileWritten` |
| 31 | an SSH key given a new passphrase | its version | the file locked anew and the new passphrase go as one version on the old (row 21): the others take it (row 2), and the old passphrase goes with the old file. Each still signs | `TestANewPassphraseGoesWithItsKeyFile`, `TestANewPassphraseOnOneComputerAndTheOthersStillSign` |
| 32 | an SSH key given a new passphrase | another new passphrase, apart | both kept, as row 6, each with the file it locks: no passphrase is ever kept with a file it doesn't open | `TestTwoPassphrasesSetApartAreBothKeptAndBothOpen`, `TestPassphrasesChangedApartAreBothKeptAndNeitherLocksTheKey` |
| 33 | an SSH key kept on this computer only | any | as row 26: neither its file, nor a new passphrase, nor the file locked anew leaves this computer | `TestAnSSHKeyKeptHereNeverLeaves`, `TestAnSSHKeyKeptOnThisComputerOnlyNeverLeavesIt` |

## Earlier values (#517)

Each item keeps its earlier values, whole, until **Forget History**
(`secret-history.md`). In the vault file each item has `history` and `forgot`;
in the sync, the history of record R is in *pages*: records of kind `secret`
whose IDs are made from R and the page's number, each a set of earlier values
and tombstones (the ID of one forgotten). A join of two copies is the union, a
tombstone wins over its value, and one set always fills the same pages.

| # | What the kakel holds | What comes, or is done | What it does | Test |
|---|---|---|---|---|
| 34 | an item | changed here: any field, a new passphrase, import with Replace | the vault keeps the item as it was, whole, as an earlier value, with when and on which computer. An edit that changes nothing keeps none | `TestEveryChangeKeepsTheEarlierValue`, `TestAnEditThatChangesNothingKeepsNoEarlierValue` |
| 35 | an item with earlier values | Put Back of one | the item is as that one was, and what it replaced is an earlier value. An SSH key's key and passphrase go back together; an earlier passphrase isn't put back on a key | `TestPutBackKeepsWhatItReplaced`, `TestAnSSHKeyIsPutBackWithItsPassphrase` |
| 36 | earlier values, syncing | a settling | they go in the record's pages, written before the record, and the others put them in their vault files. Where a page of the record waits for a key, the record waits with it, so a record never goes out before the values it replaced | `TestHistoryGoesToTheOthers`, `TestARecordWaitsWithItsPages` |
| 37 | pages of R | a copy of one, or two copies in any order | the union: every value and tombstone of either, a tombstone over its value. The same set fills the same pages on every kakel; a page no longer needed is written empty | `TestPagesJoinAsAUnion`, `TestPagesAreTheSameWhateverTheOrder`, `TestHistoryEndsTheSameInAnyOrder` |
| 38 | earlier values | Forget History | they leave the item, and their IDs go in `forgot`; the settling makes them tombstones in the pages, and writes every page without them. A computer locked or off then does the same at its next unlock. An ID forgotten anywhere is forgotten wherever it is: in any record's pages, in pages a stop left with no record, and in an earlier value that stayed on another computer, whose ID went with no value | `TestForgetHistoryClearsItEverywhere`, `TestForgetHistoryReachesAComputerThatWasOff`, `TestForgetReachesAValueThatStayedHere`, `TestForgetReachesPagesAStopLeftWithNoRecord` |
| 39 | tombstones | a copy of a page from before them: a computer away for months, a hub that puts an old copy back, a network backup file | the tombstones win, and the page is written over: the forgotten value never comes back. A value replaced apart from the forgetting has another ID, and is kept | `TestAForgottenValueNeverComesBack`, `TestAValueReplacedApartFromTheForgettingIsKept` |
| 40 | A | B, apart, other content (row 6) | the one that stays has the earlier values of both, and the other's value as an earlier value too, as made on its computer, with an ID made from that version: both changes are in History on every computer. The item of its own starts with none. Row 5: one version, both histories | `TestTwoChangesApartAreBothInHistory`, `TestTheSameChangeApartJoinsTheHistories` |
| 41 | a removed item (rows 7 to 13) | Restore, or 30 days | the history stays while the item is in Recently deleted, also the values that stayed on this computer, and comes back with Restore. With the marker (row 11) the values leave the pages and the tombstones stay. An item that comes back after (rows 9, 13) has the history the computer that brings it holds, less what was forgotten anywhere | `TestHistoryStaysWhileRemovedAndGoesWithTheItem`, `TestRestoreBringsBackHistoryThatStayedHere`, `TestAForgottenValueDoesntComeBackWithAnItemBroughtBack` |
| 42 | an item with earlier values | Keep on this computer only | they go with it into `secrets-here.json`, and so do those made while it is kept. None of them is ever in the vault file or a page. The others keep the pages of the record it was, as they keep its copy. What it had forgotten as it was kept is forgotten in those pages too, where the tombstones hadn't gone yet: the IDs alone. Forget History once it is kept does the same with the values it had from before: those IDs go to the others as tombstones, also where it is removed after. What it made while kept never leaves | `TestAKeptItemsHistoryNeverLeaves`, `TestAStopAtAnyWriteOfAKeptItemsHistoryLeaksNothing`, `TestAForgettingBeforeKeepHereReachesTheOthers`, `TestAForgettingOnAKeptItemReachesTheOthers` |
| 43 | an item kept here, with earlier values | Sync with my laptops and desktops | asked: ticked, its earlier values go with it, as the file's own. Unticked, they are forgotten, here and on the others: the IDs of those from before it was kept go as tombstones. What was forgotten, while it was kept or before, stays forgotten: the IDs go, and no value | `TestLetSyncSendsTheHistoryOnlyWhenTicked`, `TestForgottenWhileKeptStaysForgotten` |
| 44 | earlier values | past 5,000 pages or 32 MiB, as the pages hold them, or one too large for a page, or past 2 MiB new in one settling | it stays in this computer's vault file, said under History and logged by the item's ID; the edit syncs as ever. Its ID, time and computer go, with no value, within 1 MiB and 8 pages more, so Forget on another computer reaches it. Past the 2 MiB step it waits for the next settling, not said. Pages emptied of an item gone for good no longer count. Computers that settle at once, each before it has the others' pages, may go past 32 MiB together, by at most the 2 MiB step each; the next settling, which sees all of it, adds nothing more, and nothing is lost. The hub's 64 MiB leaves that room above the 32 | `TestHistoryPastTheLimitsStaysHereAndTheEditSyncs`, `TestTheLimitsCountWhatThePagesHold`, `TestOneSettlingAddsAStepOfNewValues` |
| 45 | earlier values | a backup of the vault file put back, a stop at any write, two computers that share the file | nothing is lost and nothing forgotten comes back: the backup's history joins the pages, a stop is put right by the next settling and sync, also where it kept pages out of the outbox and another computer's page, written later and holding nothing they don't, reached the hub first, and two devices read the same IDs | `TestHistorySurvivesABackupOfTheVaultFile`, `TestAStopAtAnyWriteLosesNoHistory`, `TestPagesAStopKeptBackGoOverALaterPageTheyHold`, `TestTwoComputersSharingAFileKeepOneHistory` |
| 46 | a vault file with earlier values | an older kakel | the file is version 2, and so is `secrets-here.json` with them: an older kakel refuses it, and drops nothing. A file with its history forgotten and no sync is version 1 again | `TestAFileWithHistoryIsRefusedByAnOlderKakel`, `TestAKeptFileWithHistoryIsVersionTwo`, `TestAFileWithItsHistoryForgottenAndNeverSyncedIsVersionOne` |
| 47 | an item | a settling, a rename by kakel, a passphrase made an SSH key, two copies of one key joined, a move to or from this computer only | no earlier value is made. Joined keys have both histories | `TestBookkeepingKeepsNoEarlierValue`, `TestJoinedKeysKeepBothHistories` |
| 48 | pages | a copy by a computer removed since (row 28), or sealed with an earlier secrets key (row 15) | the removed one's values are taken by IDs not known here only, its tombstones never: a stolen laptop can't forget anything, nor change an earlier value. Two values with one ID and other content (only a forging member makes them): the first by its bytes is kept on every kakel, and the clash is logged by record. A record at a page's ID that isn't a page is junk, written over and logged | `TestARemovedComputerCantForget`, `TestARemovedComputerCantChangeAnEarlierValue`, `TestPagesAreSealedAgainWithANewKey`, `TestARecordAtAPageIDDoesntStopTheHistory` |
| 49 | two SSH keys of one key and passphrase | joined (`ssh-keys-sync.md`) | the one of the lower record stays, the same on every computer, with both histories. The other's record ends as gone, a version marked joined with no item, naming the record it went into (`into`, lower than its own), made from the version it ends and that record: two that join at once write one version, as both keep the lowest, and one that joins later ends the same. Nothing goes to Recently deleted. An edit apart on the one that went wins, as over a removal (rows 8, 9), and is joined again with its edit. A computer that has the join from another follows `into`, again where that was joined, and brings the earlier values its copy has only here to the record the key lives on in, whatever its passphrase now: its item in the file; the item kept here that was it, where they stay; its Recently deleted entry where it was removed, also here while kept here; nowhere where it is gone for good. With that record not here yet, its copy keeps its mark and waits, never sent as a key of its own: a key given a new passphrase or removed after a join never comes back from a computer that was away. What was forgotten of either never comes back, also to a computer away for the join | `TestJoinedSSHKeysEndAsOne`, `TestTwoThatJoinAtOnceMakeOneVersion`, `TestAnEditApartOnAJoinedKeyIsKept`, `TestAJoinElsewhereKeepsTheEarlierValuesOnlyHere`, `TestAForgottenValueOfAJoinedKeyNeverComesBack`, `TestThreeCopiesJoinedElsewhereKeepTheValuesOnlyHere`, `TestAJoinWhereTheKeyThatStaysIsKeptHereSettles`, `TestAJoinWhereTheKeyThatStaysWasRemovedHereSettles`, `TestAComputerAwayDuringAJoinAndAForgetGetsNothingBack`, `TestAStopAtAnyWriteOfAJoinLosesNothing`, `TestAJoinOnASharedFileSettles`, `TestAJoinedCopyStaysGoneWhereTheKeyThatStaysHasANewPassphrase`, `TestAJoinWhereTheKeptKeyHasANewPassphraseKeepsOne`, `TestAKeyRemovedAfterAJoinStaysRemovedOnAComputerAway`, `TestThreeCopiesJoinedInTwoStepsWhileOneIsAway`, `TestJoinedIntoFollowsOnlyDownwards`, `TestAJoinIntoAKeptKeyRemovedElsewhereKeepsTheValueOnlyHere`, `TestARemovalAfterAJoinWhileAwayAndRestoreKeepsTheValueOnlyHere` |

The store's copy goes first, and then the file. A stop between the two leaves
the file a step behind the store, which the next settle puts right (row 20). The
user's own edit was in the file before either. A stop at any write of a settling, or of
a click, along the rows that write more than one record, loses no value on any
computer (`TestAStopAtAnyWriteLosesNothing`, and for items kept here
`TestAStopAtAnyWriteOfAKeptItemLosesNothing` and, in secrets,
`TestAStopAtAnyWriteOfAMoveLosesNothing`).

Within the store the copy held is written before the outbox. A stop between the
two leaves the outbox with an older edit of this kakel's: where the hub holds a
copy that was settled here, and the copy held is this kakel's and newer, the
next sync sends the copy held in that edit's place, and takes the older edits
out once the hub holds it. Where the stop leaves no edit of the record in the
outbox, the next full sync gives the hub the copy held over its copy settled
here, as for any record the hub lacks, and so also where that copy was made
later on an older one: the copy held is what came of it, and the clock doesn't
say which goes. A page another computer wrote later, holding nothing the pages
held don't, settles to them and is never written again, so it would otherwise
keep them from the others for good (`TestPagesAStopKeptBackGoOverALaterPageTheyHold`).
An edit of a secret never goes over the hub's copy by the clock, also where a
head says the hub holds the record back.

A file with synced items has version 2, so an older kakel refuses it, as it
does today for a newer file, and drops nothing.

An older kakel that had the file open before it had version 2 may save it once
more, as version 1, without the marks. That costs at most an item kept twice: with no
marks it is the first time again (row 24). Items equal in every field are one
again, a changed one is kept beside the synced one, named after this computer,
and a synced one missing from the file is put back. No value is lost
(`TestAnOlderKakelThatDropsTheMarksLosesNothing`).

An item kept here isn't in the file, so an older kakel never sends it.

The rest of what this kakel notes of the synced secrets is in its store
(`secrets-notes.json`), and goes with the network's folder. It is read as far
as it does: each part on its own; what doesn't read is logged, and starts anew
(`TestNotesThatPartlyDontReadKeepTheRest`). Nothing in it says what is kept
here.

## Kept on this computer only

An item kept on this computer only is not in the vault file. It is in a file of
this computer's own, `secrets-here.json`, in kakel's private folder
(`conf.Private`: the local profile, never the roaming one, and not the
network's folder, so leaving the network and joining it again keeps it). It is
sealed with the vault's data key, as the vault file is, and written as the
vault file is: whole, through a file beside it, or not at all. So no older
kakel, backup, other program or other computer sharing the vault file ever
holds a kept value, and the sync never sees one (`TestAKeptItemIsOutOfTheVaultFile`).

Every way into the vault reads both files as one list: the secrets pane,
unlock, lock and auto-lock, the passwords Quick Connect types, what an agent
asks for, an edit, Remove and the export. The pane shows a kept item as *On
this computer only*.

For each kept item the file says the record it was, if any (network, record,
version), and for each kept item removed the record, its version and when.
Those are the records this computer keeps out of the vault file (row 26): a
tombstone of record IDs, nothing of the value. Kept for good, as a backup may
bring the record back any time; Recently deleted shows the removed ones for 30
days.

A kept item gets a new ID as it is kept, so that no copy of the vault file has
its ID. A move between the two files is three writes: this computer's file
first, noting the move (`Moving` for one on its way here, `Leaving` for one on
its way back), then the vault file, then this computer's file again without the
note. Whatever is read after a stop at any of them is put right by what the
vault file says: one on its way here whose old ID the vault file still has
stays in the vault file, as it was, and its copy here goes; one on its way
back that the vault file has is there alone. No value is lost or kept twice,
and none reaches the vault file that wasn't there (`TestAStopAtAnyWriteOfAMoveLosesNothing`).

An item put into the vault with the ID of a kept one gets an ID of its own
(`TestAnItemPutWithAKeptOnesIDGetsItsOwn`).

**A file that doesn't read is never emptied.** One that doesn't read is logged
once, shown in the secrets pane, and left as it is: nothing is kept here, let
go or removed while it doesn't read, and the vault file's items are read as
ever (`TestAKeptFileThatDoesntReadIsNeverEmptied`,
`TestAKeptFileThatDoesntReadIsSaidAndKept`). The data key is the vault's for
good: a key or passphrase added or removed wraps the same data key, so the file
stays sealed right. Only a vault made anew has another data key: its file then
doesn't open, which is said, and keeping another item here first sets the old
file aside, as `secrets-here.json.unreadable-<time>`, logged and said. A file
deleted while the vault is open is written again from what is open, logged and
said until the user dismisses the line or the vault locks
(`TestAKeptFileDeletedWhileOpenIsWrittenAgain`). The pane's words are in
WORDING.md; what went wrong, with the path, is in the Window Log.

**A kept secret has no other copy unless it is exported.** It is on this
computer alone: not in the vault file, not on another computer, not in a backup
of the vault file. The export is its only backup.

**A backup of the secrets is the export.** A copy of the vault file alone never
holds a kept item. The export writes the kept ones too, with *yes* in a `here`
column, and says how many; kakel's import keeps those on this computer only
again (`TestAnExportReadBackKeepsTheKeptOnesHere`). A row marked *here* never
goes in the vault file: where this computer's file can't be written, as it
doesn't read, the import leaves it out, says how many and why, and logs it
without a name or a value
(`TestAnImportWhileTheKeptFileDoesntReadLeavesTheKeptOnesOut`,
`TestAnImportWhileTheKeptFileDoesntReadSendsNoKeptValue`). With Replace, a
*here* row replaces only a kept item, and else is a new kept item
(`TestAReplaceImportNeverPutsAKeptValueOverASyncedOne`); a synced row replaces
the synced item of its name, and a kept one only where there is no synced one
(`TestAReplaceImportOfAKeptAndASyncedItemKeepsBothValues`).

**A file lost while kakel is closed is said.** The vault file notes, for each
computer that keeps items on itself only, how many: no name and no value, and
the computer by a hash of its name and the file's path. At unlock, a note of
this computer's with no file says *2 secrets kept on this computer only are
missing*, until the user dismisses it with OK, which writes the file anew,
empty, and takes the note away: an older backup of the vault file put back,
with its note, then finds the file there and says nothing. The
note follows the file at each save of the vault file, so it is never said
falsely: not once the last kept item is removed or let sync, and not on
another computer that shares the vault file, which has its own note or none
(`TestAKeptFileDeletedWhileClosedIsSaid`, `TestAMissingKeptFileIsNeverSaidFalsely`,
`TestAKeptFileDeletedWhileClosedIsSaidOnThatComputerOnly`). An older kakel that
saves the vault file drops the notes, as it drops what it doesn't know: then
nothing is said until this kakel saves the vault file again, which puts its note
back. Silence then, never a false alarm.

One case is said that is no loss: a backup of the vault file from while this
computer kept items, put back after they were removed or let sync, and the
kept file then deleted too. The backup's note comes back with it, and with no
kept file nothing on this computer can tell that note from a real loss. It
says that secrets are missing which were removed on purpose; OK stops it.

**While the file doesn't read, nothing new comes in.** A record that isn't in
the vault file may be one kept here, so none is put in it until the file reads;
the settling says how many wait (`SecretsReport.WaitHere`,
`TestWhileTheKeptFileDoesntReadNoKeptRecordComesBack`).

**Two kakels on one computer take turns.** The desktop app and `kakel -serve`
may have the same secrets open. Each read of the two files that may lead to a
write, each write, and the settling of a move a stop cut (`settleMoves`), is
done with a lock across processes on a file beside the vault file,
`.secrets.json.lock` (`internal/filelock`). So no kakel reads between the
three writes of another's move and takes it for a move a stop cut. The system
lets go of the lock when the process ends, however it ends. A lock not had in
10 seconds is an error, said and logged, and nothing is written without it;
where the disk has no such locks, kakel goes on without, and logs that once.
Each save's count is one above the highest seen in the file, and a file with
the same count and another seal is read as another kakel's write
(`TestALookDuringAMoveByAnotherKakelLosesNothing`,
`TestTwoKakelsThatSaveTheSecretsAtOnceLoseNothing`,
`TestALockHeldTooLongIsAnErrorAndADeadKakelHoldsNone`).

**Keep here and Let sync say what happened.** A move whose last write of this
computer's file failed stands, and says so (`secrets.ErrMoveStands`); one whose
settling after it failed says it moved (`netmember.ErrSyncAfter`), so the page
never says a secret didn't move when it did (`TestAMoveWhoseLastWriteFailsSaysItStands`,
`TestAMoveWhoseSyncAfterFailsSaysItMoved`). A new password typed for a login
of a kept item, which answers other logins too, is kept here as well.

## What is never synced

Admin keys, carried keys, phone keys and the vault key stay on their computer,
and none can be an SSH key item: a key file that is one of the network's keys,
a key kakel carries, or a key that unlocks this computer's secrets is refused
with a sentence that says which. One that comes anyway, from a computer where it
wasn't refused, is taken as any record, never refused by the sync, and never
signed with here: its row says why (review/ssh-keys-sync.md). A passphrase
saved for a key file (`File` set) becomes an SSH key, with the file it opens,
while syncing is on; one whose file isn't there, doesn't open or is refused
stays a passphrase on this computer, and says why. So does an item kept here
(it isn't in the vault file), a note over 60 KiB, a key file over 32 KiB, and any
past the 5,000th record.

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
beside it (row 26).
A settled version, or an item of its own, that can't be written is never
written: the copies it came from wait beside, and nothing stops the rest.

## What is never logged

No value, and no name. A copy that won't open, a clash or a split is logged by
the record's ID alone.

## What the hub learns

How many there are, their padded sizes, and when each changes.
