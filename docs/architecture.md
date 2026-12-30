# Architecture

## Build on giants, but not on pfSense

pfSense and OPNsense are FreeBSD systems. Their firewall (`pf`) lives in the FreeBSD kernel, so
they cannot run in a Linux container, and neither offers an official Raspberry Pi build. There is
no code to build on for this goal.

The parts that are hard to get right already exist in Linux, and spudrouter uses them:

| Job | Done by |
| --- | --- |
| Routing, firewall, NAT, counters | Linux kernel (`nftables`, conntrack) |
| VLANs, addresses, neighbours, choice of internet connection | Linux kernel (netlink, policy routing) |
| Speed limits, smart queues | Linux kernel (`tc`: HTB and CAKE) |
| DHCP and DNS | `dnsmasq` |
| **Everything a person touches** | **this repository**: model, safety, discovery, panel, updates |

Packets never pass through the container's program. It only configures the kernel, so routing speed
is the kernel's, and the internet keeps working while the container restarts or updates. Only DHCP
and DNS pause for those seconds.

## Layout

| Path | Contents |
| --- | --- |
| `internal/config` | The declarative configuration and all validation |
| `internal/render` | Configuration to nftables and dnsmasq text. Pure, no system access |
| `internal/engine` | Plan, apply, confirm, undo, repair |
| `internal/netstate` | Reads cards, addresses, routes |
| `internal/wan` | Health and speed of internet connections, and which one to use |
| `internal/usage` | Data totals per day |
| `internal/devices`, `internal/monitor` | Discovery, traffic, latency |
| `internal/names`, `internal/mdns` | Encrypted DNS and block lists for dnsmasq; device announcements between networks |
| `internal/shield`, `internal/portmap`, `internal/flows` | Address lists; ports that devices open; live connections |
| `internal/exposure`, `internal/tools` | What the internet reaches; ping, trace, wake, record |
| `internal/notify`, `internal/ddns` | Messages and public names. Their secrets stay out of backups |
| `internal/api`, `internal/auth`, `internal/webui` | Panel server |
| `web` | React panel, using the Spudshell design system |
| `deploy` | Compose files, installer, host-side updater |

## Rules the code keeps

1. **Own little, and know what.** One table, `inet spudrouter`. Added VLANs, addresses, routes and queues are recorded in `owned.json` before they are created. Leaving managed mode removes exactly those. An address the host already had is used, not owned.
2. **Never trust a guess.** Suggested roles are shown in the panel. The firewall uses only roles the owner chose.
3. **Filter before connect.** Rules load before a new network gets its address.
4. **Every change can fail.** Apply, then confirm within 60 seconds, or five minutes when the router's own address changes. The old address works until then. `pending.json` makes this hold across crashes.
5. **Repair drift.** Every 16 seconds, and when a card changes, it compares the whole ruleset, routes, addresses and queues with what it set, and puts back what differs. A failed repair is tried again, and until it works the health check fails.
6. **Validate, then render.** No text reaches nftables or dnsmasq unless it matches a strict pattern.

The one exception to rule 1: when Docker's own forward chain drops by default, accept rules marked
with the comment `spudrouter` go into `DOCKER-USER`, because an accept in one table cannot override
a drop in another. They only cover traffic between home networks, the internet and tunnels. Docker
keeps deciding what reaches its containers.

## Internet connections

spudrouter does not change the host's own routes, metrics or NetworkManager profiles. It adds
routing rules (priorities 5190 to 5201, 20000 and 20001) that point to its own tables:

| Table | Contents |
| --- | --- |
| 8480 | The default route of the connection in use |
| 8481 and up | One per connection, so an answer leaves through the connection the request came in on |

Without the rules the host routes as before, which is what happens in observe mode.

- **Working?** Two ping rounds without an answer (every 3 s on the connection in use, every 9 s on the others) lead to a small web request. Only if that fails too, the connection counts as down. It must work five rounds in a row to be used again. A provider's login page, seen twice in a row on every test page, does not count as internet. A connection that fails again within six hours waits longer each time before it is used again: one minute, then two, up to 30.
- **Fast enough?** Checked only if you set a minimum speed. Normal traffic above the minimum is proof enough. Without such proof for 30 minutes, or when the connection looks bad, a small download measures it. Two slow results in a row are needed. A test uses at most 10 MB, and all tests of a connection at most 200 MB a day.
- **Data plan used up?** Then it is the last choice, or no choice at all, as you set.
- **If nothing qualifies**, the best connection that is plugged in stays in use.
- Connections that are open during a switch break and start again, because the public address changes.

Dynamic DNS, only if you add a name, asks `1.1.1.1` or `api.ipify.org` for the public address.

The checks contact 1.1.1.1 and 9.9.9.9 (ping), 1.1.1.1 and 8.8.8.8 (names), `gstatic.com` and `cloudflare.com` (web), and
`speed.cloudflare.com` (speed). `SPUDROUTER_PING`, `SPUDROUTER_CHECK`, `SPUDROUTER_SPEED_DOWN` and
`SPUDROUTER_SPEED_UP` in `/opt/spudrouter/.env` change that. `off` turns pings or web checks off.

### A connection of its own

The first packet of a connection from home gets a mark in the connection table: the one of the
device, else of its network, else, with balancing, one chosen from the addresses of both ends.
The mark selects the routing table of that internet card. Traffic between home networks is never
marked. A dead connection leaves the maps, so new traffic takes the one in use. "Only this one" is
a separate firewall rule by card, so it also holds in the seconds before a failure is noticed.

## Remote access

The VPN is an ordinary network whose card is the WireGuard interface `spudvpn`. The panel makes a
device's private key, shows it once and forgets it. The router's own key is in `/data/vpn.json` and
in no backup. Source addresses of the VPN are only accepted from its interface.

Networks behind a remote device get a route into the tunnel. They must not overlap any network of
this router. Their addresses, too, are only accepted from the tunnel, and they get no internet here.

### VPN providers

Each provider is an interface `spudc-<id>` with a routing table of its own. It is used only by the
devices and networks that name it. Their DNS questions are sent to the provider's server, so they do
not show up at the internet provider. Keys are in `/data/tunnels.json` and in no backup.

## Address lists and open ports

Lists and country ranges are loaded into nft sets every day. The last ones stay in force when a
download fails. Lists work in both directions, countries only for connections from outside.
A device may open ports only to itself, only in a network with full access that allows it, and never
one that is already in use. Such a port ends with its lease.

## DNS

dnsmasq answers. Two things it cannot do are done beside it: a forwarder on `127.8.4.80:5300`
that only speaks TLS and never falls back to plain text, and block lists. A list becomes one file of
names, which dnsmasq checks and loads. Exempt devices are redirected to a second dnsmasq on port
5354 that has no list and asks the first one for the names of home. 240,000 names take about 25 MB and a third of a second.

## Speed limits

The queues have the handle `5d0:` on LAN cards (download) and internet cards (upload). A connection's
download limit uses an extra link named `spudq-<card>`. A card that already carries another program's
queues is refused in the plan, never taken over. Traffic inside the home does not pass a limit.

## Living with other software

- **NetworkManager** keeps running and keeps the internet connection (DHCP client, Wi-Fi).
- **Docker, Tailscale** and other tables are left alone. Ports published by Docker stay reachable from the internet side.
- **A quota or limit tool:** its nftables table keeps working beside ours, but its `tc` queues do not. Stop it before you set speed limits here.
- **Technitium or Pi-hole:** choose "Another server" for DNS and DHCP. Reservations must then be made there too.
- Old hand-made accept rules in `DOCKER-USER` do no harm: spudrouter's own drops still apply.
- **A VPN that takes all traffic of the host:** taking over is refused if its routing rules would be bypassed.

## Moving an existing router over

1. Install in observe mode. Compare the devices and cards with what you know.
2. Set roles. Add the existing network with the address the router already has, and leave DHCP and DNS on "Another server".
3. Reinstall with `--managed`, take over, and test from a home device before confirming. If a service on the router must be reachable from the internet side, open its port first.
4. Later, and separately, move DHCP: stop the old server, then switch to built-in. Lower the old lease time a day before.

## Who may talk to what

Everything is dropped unless a rule allows it.

| From | To the router | To the internet | To home networks | To containers |
| --- | --- | --- | --- | --- |
| Home (full access) | yes | yes | yes | published ports |
| Guests | DHCP, DNS, ping | yes, but no private addresses behind the provider | only the DNS server that DHCP names | only as DNS server |
| Cameras (isolated) | DHCP, DNS, ping | no | only the DNS server that DHCP names | only as DNS server |
| Internet | ping, open ports | | port forwards | published ports, or only those you choose |
| Containers, VPN into the house | yes | yes | yes | Docker decides |
| A card without a role | like the internet | no | no | published ports |

Your own rules go before this table, the first that fits decides. They cannot lift a block or a pause.
If new devices have to wait for approval, one that you have not accepted reaches only the router.

If you replace a home card with another one, the new card has no role yet and the panel is closed to
it. Open the panel through Tailscale, or run `spudrouter release` as the README shows, and set the role.

A VPN that carries the host's default route counts as internet, not as home.

The panel decides by the interface a connection arrives through, for IPv4 and IPv6, in both modes.
Before anything is set up, a machine with one card also accepts its own private network.

## Signing in

A session has two halves. The cookie alone is not enough, because browsers send it to every program
on the same address, whatever the port. The other half stays in the storage of the panel's own port.
A code from an authenticator app (RFC 6238) can be required as well, and each works once. The second
password opens a session that may only read. `reset-password` on the machine removes both.
Five wrong passwords or codes lock out that address for a minute, not everybody.

HTTPS works on the same port. The router signs its own certificate with an authority that is limited
to private addresses and local names. To use your own, put `cert.pem` and `key.pem` in `tls` inside
the data volume. `SPUDROUTER_HTTPS=require` in `/opt/spudrouter/.env` turns plain HTTP off.

## While the host starts

`spudrouter-early.service` loads the last ruleset before the network and Docker start, so the router
never forwards unfiltered. It needs `nft` on the host and does nothing without it.

## Limits

- IPv4 only. IPv6 is not routed.
- Traffic charts of 10 minutes and 24 hours are kept in memory. The one of 30 days is on disk, by hour. Data totals are written to disk every minute, so a power cut can lose that much.
- Balancing spreads devices over connections. A single download does not get faster.
- `ip_forward` must be on. Docker does this on the host by default. With several connections, `rp_filter` must be 0 or 2. The panel warns otherwise.
- Not tested on real hardware beyond one Raspberry Pi 5.
