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
| `internal/api`, `internal/auth`, `internal/webui` | Panel server |
| `web` | React panel, using the Spudshell design system |
| `deploy` | Compose files, installer, host-side updater |

## Rules the code keeps

1. **Own little, and know what.** One table, `inet spudrouter`. Added VLANs, addresses, routes and queues are recorded in `owned.json` before they are created. Leaving managed mode removes exactly those. An address the host already had is used, not owned.
2. **Never trust a guess.** Suggested roles are shown in the panel. The firewall uses only roles the owner chose.
3. **Filter before connect.** Rules load before a new network gets its address.
4. **Every change can fail.** Apply, then confirm within 60 seconds. `pending.json` makes this hold across crashes.
5. **Repair drift.** Every 16 seconds, and when a card changes, it restores a flushed table, a lost address or a stopped DHCP server.
6. **Validate, then render.** No text reaches nftables or dnsmasq unless it matches a strict pattern.

The one exception to rule 1: when Docker's own forward chain drops by default, accept rules marked
with the comment `spudrouter` go into `DOCKER-USER`, because an accept in one table cannot override
a drop in another.

## Internet connections

spudrouter does not change the host's own routes, metrics or NetworkManager profiles. It adds
routing rules (priorities 5190 to 5201, 20000 and 20001) that point to its own tables:

| Table | Contents |
| --- | --- |
| 8480 | The default route of the connection in use |
| 8481 and up | One per connection, so an answer leaves through the connection the request came in on |

Without the rules the host routes as before, which is what happens in observe mode.

- **Working?** Two ping rounds without an answer (every 3 s on the connection in use, every 9 s on the others) lead to a small web request. Only if that fails too, the connection counts as down. It must work five rounds in a row to be used again. A provider's login page does not count as internet.
- **Fast enough?** Checked only if you set a minimum speed. Normal traffic above the minimum is proof enough. Without such proof for 30 minutes, or when the connection looks bad, a small download measures it. Two slow results in a row are needed.
- **Data plan used up?** Then it is the last choice, or no choice at all, as you set.
- **If nothing qualifies**, the best connection that is plugged in stays in use.
- Connections that are open during a switch break and start again, because the public address changes.

The checks contact 1.1.1.1 and 9.9.9.9 (ping), 1.1.1.1 and 8.8.8.8 (names), `gstatic.com` and `cloudflare.com` (web), and
`speed.cloudflare.com` (speed). `SPUDROUTER_PING`, `SPUDROUTER_CHECK`, `SPUDROUTER_SPEED_DOWN` and
`SPUDROUTER_SPEED_UP` change that.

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

## Moving an existing router over

1. Install in observe mode. Compare the devices and cards with what you know.
2. Set roles. Add the existing network with the address the router already has, and leave DHCP and DNS on "Another server".
3. Reinstall with `--managed`, take over, and test from a home device before confirming. If a service on the router must be reachable from the internet side, open its port first.
4. Later, and separately, move DHCP: stop the old server, then switch to built-in. Lower the old lease time a day before.

## Limits of v0.2

- IPv4 only. IPv6 from the internet side to home networks is dropped, not routed.
- The panel uses plain HTTP. It refuses the internet side and unknown host names.
- Traffic charts are kept in memory: 10 minutes in detail, 24 hours by minute. Data totals are kept on disk.
- Up to a minute of data totals can be lost in a power cut.
- One connection is used at a time. Load is not spread over several.
- `ip_forward` must be on. Docker does this on the host by default. With several connections, `rp_filter` must be 0 or 2. The panel warns otherwise.

## Next, in this order

1. **WireGuard** for access from outside, with QR codes.
2. **DNS filtering** per network.
3. **HTTPS** for the panel.
4. **IPv6** with prefix delegation.
5. **Wi-Fi access point** (`hostapd`).
6. **A second router** as standby.
7. **OS image for dedicated machines.** The container stays the main product. The same binary on a minimal, read-only Debian or Alpine image with two system partitions, for updates that can go back. The program must then own what the host does today: DHCP client, PPPoE, Wi-Fi, time and kernel settings. Keep those behind the engine, so the container and the OS stay one codebase.
