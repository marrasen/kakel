// Package network holds the rules of a kakel network: which kakels are
// yours, what they may write, and how shared config is sealed so a
// relay can store it without reading it. It does no networking and
// draws nothing. The relay (#347), enrolment (#349) and sync (#351)
// build on it.
//
// The parts, and what each is for:
//
//   - Roster: the signed list of your kakels. Each Device has a role, a
//     device key (who it is), a network host key (pinned, so it is
//     reached without a fingerprint question) and a box key (which
//     receives the data key). The roster also lists the admin keys,
//     the recovery box key and the relays with their certificate pins.
//     Sign makes a version; Verify accepts the next one only when an
//     admin of the version before signed it and it is exactly one up,
//     so nobody else can add a device and nothing can go back. Trust
//     takes a first roster from an invite, and Recover from the
//     recovery code. Keep every version: a kakel that is behind, or
//     recovering, needs the run of versions since the one it trusts.
//   - Invite: a one-use way in. Its secret derives the enrolment key
//     (the relay knows only its public half, to let the joining kakel
//     in) and the key that seals the joining kakel's Enrolment, so the
//     relay passing it on can neither read nor change it.
//   - Record: one item of shared config. The writer signs the record in
//     the clear (with its ID, kind and revision), and Seal then seals it
//     with the network's data key with ID, kind, revision and epoch as
//     extra data, so the relay cannot move a record to another ID or
//     revision. An admin can seal a record again under a new epoch and
//     the writer's signature still holds. OpenRecord checks all of it,
//     and who may write what. A deleted record stays as a marker.
//     Unknown kinds and fields are kept: the signed bytes are never
//     encoded again.
//   - Head: each writer signs the revisions of the records it wrote
//     last. Heads.Check catches a relay serving an old revision of one
//     record.
//   - DataKey: the key records are sealed with, one per epoch.
//     WrapDataKey wraps it for a box key with HPKE (RFC 9180), for each
//     device and for the recovery box key.
//   - RecoveryCode: at least 128 bits on paper. It derives one more
//     admin key and one more box key, to take the network back and read
//     its config. The kakel that makes a code puts its admin key in
//     the roster and vouches for that version with it, so Recover can
//     tell the real roster from one a relay made up.
//   - Store: the local copy, on disk under a directory it is given. It
//     keeps every roster version, the newest copy of each record, the
//     heads, the wrapped data keys, the outbox of edits not yet sent and
//     the invites this kakel made. Every file is written whole with
//     internal/newfile, and never over another.
//
// When two kakels change one record, the later edit wins (Newer); no
// fields are merged. Accepting a record from a relay takes three
// checks: OpenRecord (signature, seal, who may write it), Heads.Check
// (not older than a head says) and Newer (it beats the copy held).
package network
