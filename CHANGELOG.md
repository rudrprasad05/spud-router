# Changelog

## v0.6.0

Nothing changes on a running router until you switch something on.

- Connect two houses. A remote device can be another router with its own networks behind it.
- Block nothing for chosen devices or networks, such as a work computer.
- Import reserved addresses from Pi-hole, OpenWrt, OPNsense, pfSense, MikroTik, Kea, ISC DHCP or a table. The file is read in your browser only.
- Traffic history of a month, kept across restarts.
- Send every event to a log server (syslog).

## v0.5.0

Nothing changes on a running router until you switch something on.

- VPN providers. Send a device or network out through any provider that gives you a WireGuard file, with a kill switch if you want one. Its DNS questions go the same way.
- Keep out known attackers and whole countries, with lists that renew themselves.
- Consoles and games may open ports by themselves (UPnP and NAT-PMP), if you allow it for their network. You see each port and can close it.
- See what a device is connected to right now.
- Codes from an authenticator app when you sign in.
- A second password for people who may look and not change anything.
- Choose when updates are installed: at any time, in a window of two hours, or only when you ask. The panel shows what is new.
- A short setup guide for a new router.

## v0.4.1

v0.4.0 was tagged but never published, because its release checks could not start. Its changes are all here.

Nothing changes on a running router until you switch something on.

- Remote access with WireGuard. Add a phone by scanning a QR code. Rules, limits, pauses and schedules work for it like for any network.
- Block lists for advertising, tracking and malware, with your own exceptions. The last lists stay in force when a download fails.
- Encrypted DNS to the internet (DNS over TLS), and answers for devices that try to use other DNS servers.
- Printers, speakers and screens can be found from other networks (mDNS).
- Give a device or network its own internet connection, with or without another one as a reserve.
- Use all internet connections at the same time.
- Two connections can share one data plan.
- Removing a network also removes the rules, limits and schedules that name it.

## v0.3.0

Nothing changes on a running router until you switch something on.

- Pause the internet of a device or network at once, without a review.
- "Open to the internet" lists everything strangers can reach. One switch closes container ports, except those you choose.
- Rules between networks. Port forwards with ranges, TCP and UDP together, allowed senders, and a switch.
- New devices can wait for your approval.
- Own DNS names with wildcards, and separate DNS servers for some domains.
- Notifications by ntfy, Telegram, mail or webhook.
- Dynamic DNS with DuckDNS, Cloudflare or any service with a web address.
- API keys, an API guide, and metrics for Prometheus.
- Ping, trace, wake up, and traffic recording.
- Dark mode, and the panel can be added to a phone's home screen.

## v0.2.2

v0.2.1 was tagged but never published, because its release checks failed. Its changes are all here.

An independent review of v0.2.0 found the problems below. Each fix has a test.

### Security

- Network cards without a role are treated like the internet. Before, they were trusted. Taking over is refused while such a card carries the internet connection.
- Guests can no longer reach private networks behind the provider's router.
- Container ports that Docker does not publish are no longer reachable from home networks.
- Traffic with a made-up sender address no longer leaves the house.
- The panel decides by the interface a connection arrives through, also for IPv6 and before setup.
- The session cookie alone no longer opens the panel. **You have to sign in again after this update.**
- Wrong passwords lock out only the address they come from, and no longer fill the activity log.
- HTTPS on the same port, with a certificate authority that is limited to local addresses and names.
- DHCP and DNS run under their own account. Installations from before this version need `install.sh` once for that.
- A device can no longer take the name `wpad`, and guests cannot take names at all.
- A device keeps its speed limit when it takes more addresses.
- The firewall is loaded before the network when the host starts (needs `install.sh` once).
- The signing key is only visible to a job that runs no code of other projects. The installer is signed.

### Fixes

- The whole ruleset is compared, so a flushed table or a foreign rule is repaired. A failed repair is tried again.
- The health check covers firewall, routes, queues, DHCP and DNS. An update that breaks one of them goes back.
- Running the installer again keeps the mode. Before, it returned a managed router to observing.
- Guests can use a DNS server in a container or on another device, if DHCP names it.
- Other DHCP servers are also found when one of ours is running already, and inside new VLANs.
- One blocked test page no longer takes a connection down. Failing connections wait longer each time, or as long as you set.
- Speed tests use at most 200 MB a day for each connection.
- A damaged configuration falls back to the last good revision. `release` works without one.
- Three addresses no longer make a device a repeater for good. You can say that it is one device.
- When the router's address changes, the old one works until you confirm.
- Bonds and bridges can have a role. Wi-Fi cards with changing addresses keep theirs.
- The panel shows failed, held back and overdue updates.
- `install.sh --uninstall`.

## v0.2.0

Several internet connections with failover, speed limits, data plans, schedules, usage, backup, Technitium import.

## v0.1.0

First release: cards, devices, networks, VLANs, DHCP, DNS, firewall, changes that undo themselves, signed updates.
