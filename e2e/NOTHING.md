# The goal of "A network from nothing": how to turn your stage on

`TestFromNothing` (`nothing_linux_test.go`) follows Robin through the day
in `review/network-from-nothing-plan.md`. It can't pass yet. Each stage
has a switch, `on`, and names the issues it `needs`. Until they are
built, a stage is done over a stand-in, with today's pages, or left out.
Either way the test ends as **skipped**, and lists what waits.

## The issues

Tick yours in the pull request that builds it.

- [ ] #460 QUIC beside WireGuard. Stage: make
- [ ] #461 The way to a hub. Stages: make, away
- [ ] #462 The hub in the desktop kakel. Stages: all from make to remove, but secret
- [ ] #463 The hub on a server. No stage: Robin has none
- [ ] #464 A new hub. Stage: newhub
- [ ] #465 Everything is lost. Stage: lost
- [ ] #466 Make a network, step by step. Stages: make, office
- [ ] #467 Join in one page. Stages: laptop, cabin, office
- [ ] #468 The phone's first time. Stage: phone
- [ ] #469 Hub and relay. No stage: it is words
- [ ] #470 Linux arm64. No stage: the test runs on one kind of computer
- [ ] #471 Pushes that can't jam. No stage: it has tests of its own
- [ ] #472 Who may open secrets. Stage: secret
- [ ] #473 Secrets records. Stage: secret
- [ ] #474 Secrets in the app. Stages: secret, lost
- [ ] #475 The docs, and a stranger's try. No stage: people do it

## Turning a stage on

1. Run it early, by its issues or its name. It stops at the first thing
   it doesn't find, names the issue, and prints what the window shows:

       KAKEL_E2E_NOTHING=1 KAKEL_E2E_NOTHING_ON=make KAKEL_E2E_SHOTS=/tmp/shots \
         go test ./e2e -run TestFromNothing -v -timeout 30m

2. Make it pass. The words it looks for are the plan's. If the mockups
   changed a word, change it in the stage. Don't drop a check.
3. Tick your issue above. If all the issues in a stage's `needs` are
   ticked, set its `on: true` and delete its stand-in.

`TestNothingStagesAreTurnedOn` fails when the list and the switches
disagree: an issue ticked while its stage still waits, or a stage on
before its issues are ticked.

## Putting the hub in the stand-in's place (#462)

The stand-in is today's network relay, over TCP, run beside the desktop's
kakel with a TCP port forwarded. All of it is in `makeToday`. When the
desktop's kakel can be a hub, start it there from its page instead, with
only a UDP port forwarded, and call `setHub` with no `relay`. That is the
whole change. The stages after it run over the hub from then on, also
those that still use today's pages, and the test fails if:

- the hub's computer listens on TCP anywhere but at Direct at home's port,
- TCP comes in from the internet through home's router, or
- nothing has the hub's UDP port.

Do this in #462, and don't wait for the pages of #466. A stage that is on
also fails while the hub is the stand-in.

## What it runs on

Each computer has a Linux network namespace behind a pretend router
(`homenet_linux_test.go`), so only a forwarded port gets in. An ordinary
user can make them. Ubuntu 24.04 and later must be told to allow it:

    sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0

It also needs `Xvfb`, `ip` and `nft`. It opens no browser. CI runs it as
the part `from-nothing`, and keeps a picture of every window after each
stage.
