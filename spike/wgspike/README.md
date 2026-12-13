# kakel-wgspike

A throwaway test server for issue #405. Never merge it.

It runs WireGuard on one UDP port with a userspace network stack (gVisor),
so it needs no root, no kernel module and no `wg0` device. A phone with
the WireGuard app scans its QR code and can then reach:

- `http://10.98.99.1/`: a page showing the phone's address, a server
  clock that ticks every second (it turns red with "no answer for N s"
  when the tunnel stalls), and a count of DNS queries seen.
- `http://10.98.99.1/5mb`: 5 MB of bytes, the same on every run.
- DNS at `10.98.99.1:53` (UDP): `spike.kakel` is `10.98.99.1`, every other
  name goes to the upstream resolver.
- Each `-forward` address: plain TCP passed on to a LAN target.

## Build

```
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o kakel-wgspike ./spike/wgspike
```

The result is one static Linux binary, about 10.5 MB.

## Run

```
./kakel-wgspike -port 51821 -dir ~/wgspike -endpoint picard.example:51821
./kakel-wgspike -port 51820 -dir ~/wgspike -endpoint <home public IP>:51820 \
    -forward 10.98.99.2:80=<desktop LAN IP>:3774
```

It prints the phone's WireGuard config and a QR code of it, and writes
both to `-dir` as `client.conf` and `client.png`. The terminal QR is drawn
for a dark terminal background; on a light one, scan `client.png`
instead. Stop it with Ctrl+C or `kill <pid>`.

The UDP port must be open in the firewall (`sudo ufw allow 51821/udp`)
and in the VPS provider's panel if there is one.

| Flag | Default | What it does |
|---|---|---|
| `-port` | `51820` | UDP port WireGuard listens on. |
| `-dir` | `wgspike` | Folder for `server.key`, `phone.key`, `client.conf`, `client.png`. Keys are made on first run and kept, so the phone's tunnel keeps working after a restart. |
| `-endpoint` | this machine's outbound address and `-port` | `host:port` the phone dials. Written into the config. Set it to the public name or address. |
| `-upstream` | first `nameserver` in `/etc/resolv.conf`, else `1.1.1.1:53` | Where names other than `spike.kakel` are sent. |
| `-forward` | none | `10.98.99.N:port=host:port`. Repeatable. N is 2 to 254. |
| `-v` | off | Log WireGuard's own messages. |
| `-check <config>` | | Client mode: bring up a WireGuard client from a config and run the checks below through the tunnel. |
| `-check-forward <addr>` | | With `-check`, also GET `http://<addr>/`, e.g. `10.98.99.2:80`. |

The phone's config:

```
[Interface]
PrivateKey = <phone key>
Address = 10.98.98.2/32
DNS = 10.98.99.1
MTU = 1280

[Peer]
PublicKey = <server key>
Endpoint = <-endpoint>
AllowedIPs = 10.98.99.0/24
PersistentKeepalive = 25
```

`AllowedIPs` is only the spike's own range, so the phone's other traffic
does not go through the tunnel. `DNS = 10.98.99.1` does send all the
phone's DNS queries to the spike while the tunnel is on.

## Check it from a computer

From any machine that can reach the UDP port:

```
./kakel-wgspike -check ~/wgspike/client.conf -check-forward 10.98.99.2:80
```

It fetches the page, `/5mb` (and checks its hash), resolves `spike.kakel`
and `example.com` through the tunnel's DNS, opens `http://spike.kakel/`,
and the forward. Only one client at a time can use the one phone key.

`go test ./spike/wgspike/` does the same on loopback, with a local HTTP
server as the forward target.
