# Architecture

## Build on giants, but not on pfSense

pfSense and OPNsense are FreeBSD systems. Their firewall (`pf`) lives in the FreeBSD kernel, so
they cannot run in a Linux container, and neither offers an official Raspberry Pi build. There is
no code to build on for this goal.

The parts that are hard to get right already exist in Linux, and spudrouter uses them:

| Job | Done by |
| --- | --- |
| Routing, firewall, NAT, counters | Linux kernel (`nftables`, conntrack) |
| VLANs, addresses, neighbours | Linux kernel (netlink) |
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
| `internal/devices`, `internal/monitor` | Discovery, traffic, latency |
| `internal/api`, `internal/auth`, `internal/webui` | Panel server |
| `web` | React panel, using the Spudshell design system |
| `deploy` | Compose files, installer, host-side updater |

## Rules the code keeps

1. **Own little, and know what.** One table, `inet spudrouter`. Added VLANs and addresses are recorded in `owned.json` before they are created. Leaving managed mode removes exactly those. An address the host already had is used, not owned.
2. **Never trust a guess.** Suggested roles are shown in the panel. The firewall uses only roles the owner chose.
3. **Filter before connect.** Rules load before a new network gets its address.
4. **Every change can fail.** Apply, then confirm within 60 seconds. `pending.json` makes this hold across crashes.
5. **Repair drift.** Every 16 seconds, and when a card changes, it restores a flushed table, a lost address or a stopped DHCP server.
6. **Validate, then render.** No text reaches nftables or dnsmasq unless it matches a strict pattern.

The one exception to rule 1: when Docker's own forward chain drops by default, accept rules marked
with the comment `spudrouter` go into `DOCKER-USER`, because an accept in one table cannot override
a drop in another.

## Living with other software

- **NetworkManager** keeps running and keeps the internet connection (DHCP client, Wi-Fi).
- **Docker, Tailscale** and other tables are left alone. Ports published by Docker stay reachable from the internet side.
- **A quota tool with its own nftables table** keeps working. nftables runs both, and a packet must pass both.
- **Technitium or Pi-hole:** choose "Another server" for DNS and DHCP. Reservations must then be made there too.
- Old hand-made accept rules in `DOCKER-USER` do no harm: spudrouter's own drops still apply.

## Moving an existing router over

1. Install in observe mode. Compare the devices and cards with what you know.
2. Set roles. Add the existing network with the address the router already has, and leave DHCP and DNS on "Another server".
3. Reinstall with `--managed`, take over, and test from a home device before confirming. If a service on the router must be reachable from the internet side, open its port first.
4. Later, and separately, move DHCP: stop the old server, then switch to built-in. Lower the old lease time a day before.

## Limits of v0.1

- IPv4 routing only. IPv6 from the internet side to home networks is dropped, not routed.
- The panel uses plain HTTP. It refuses the internet side and unknown host names.
- Traffic history is kept in memory: 10 minutes in detail, 24 hours by minute.
- No access from home to your own public address for port forwards (hairpin NAT).
- `ip_forward` must be on. Docker does this on the host by default.

## Next, in this order

1. **Several internet connections:** health checks, failover, and a data budget per connection. This would replace a separate quota tool.
2. **Smart queues (CAKE)**, so one download does not slow down calls.
3. **WireGuard** for access from outside, with QR codes.
4. **DNS filtering** per network, and schedules per device ("no internet after 21:00").
5. **IPv6** with prefix delegation.
6. **Wi-Fi access point** (`hostapd`).
7. **Encrypted backup** and a second router as standby.
8. **OS image.** The same binary on a minimal, read-only Debian or Alpine image with two system partitions, for updates that can go back. The program must then own what the host does today: DHCP client, PPPoE, Wi-Fi, time and kernel settings. Keep those behind the engine, so the container and the OS stay one codebase.
