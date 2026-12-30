# spudrouter

Turns a Linux machine you already use, such as a Raspberry Pi, into a router. It runs in one
Docker container next to everything else on the machine. There is nothing to flash.

**Status:** young. Tested in simulated networks on every release, and in daily use on one Raspberry Pi 5.

![Overview of the panel](docs/img/overview.png)

## What it does

- **Network cards** appear by themselves. A role (Internet, LAN) belongs to the card's built-in hardware address, so it survives a different USB port or name. Bonds and bridges can have a role too.
- **Devices** appear by themselves, with maker, name, addresses and traffic. Devices behind a Wi-Fi repeater are kept apart.
- **Networks and VLANs**, each with an access level: everything, internet only (guests), or nothing (cameras). Restricted networks can still use the DNS server you give them.
- **DHCP and DNS** built in, or left to Technitium, Pi-hole or another server. It looks for other DHCP servers, also inside a new VLAN, before it starts its own.
- **Several internet connections** in the order you choose. If one fails, is too slow, or has used up its data plan, the next takes over. Switch by hand at any time.
- **Speed limits** for a device, a network or a whole connection, separate for download and upload. The strictest wins.
- **Smooth calls during downloads** (CAKE queues) on every connection with a limit.
- **Data usage** per device and connection, by day, kept across restarts.
- **Schedules** that switch off the internet of a device or network at set times.
- **Pause the internet** of a device or network with one tap, for a time or until you resume it.
- **See what is open to the internet**: port forwards, containers and services in one list. Docker opens every published port; one switch closes all but those you choose.
- **Rules between networks**, such as "guests may print". New devices can wait for your approval.
- **Remote access** with WireGuard. Scan a QR code and your phone is at home.
- **Two houses as one network**, when the other side has a router with WireGuard.
- **Blocking of ads, tracking and malware** for the whole house, with exceptions for devices and networks, **encrypted DNS**, and answers for devices that try to go around it.
- **Printers and speakers across VLANs** (mDNS).
- **VPN providers** such as Mullvad or Proton for chosen devices or networks.
- **Known attackers and countries** kept out, with lists that renew themselves.
- **Ports for consoles and games** (UPnP, NAT-PMP), per network, each visible and closable.
- **Live connections** of a device, with names.
- **A connection for each device or network**, with a kill switch if you want one, or all connections at once.
- **Your own DNS names**, with wildcards, and separate servers for some domains.
- **Alerts** by ntfy, Telegram, mail, webhook or syslog, and a public name that follows your address (DuckDNS, Cloudflare, others).
- **[API](docs/api.md)** with keys, for Home Assistant and scripts, and metrics for Prometheus.
- **Tools:** ping, trace, wake a sleeping device, record traffic for Wireshark.
- **Sign in with an authenticator app**, and a second password that only looks.
- **Signed updates** at a time you choose. A version that does not start is taken back.
- **Backup and restore**, and import of reserved addresses from Technitium, Pi-hole, OpenWrt, OPNsense, pfSense, MikroTik and others.
- **Reserved addresses, blocked devices, port forwards** with ranges and allowed senders.
- **Monitoring:** traffic per card for a month and per device, latency, packet loss, connections, activity log.
- **Changes that undo themselves.** You see the exact plan first. After applying you have 60 seconds to confirm, or the old configuration returns, also after a crash or power cut.

## Two modes

| Mode | Container permission | Effect |
| --- | --- | --- |
| Observe (default) | no `NET_ADMIN` | Watches only. The kernel refuses any change |
| Managed | `NET_ADMIN` | Owns one nftables table, plus the VLANs, addresses, routing rules and queues it added, and a few marked rules in Docker's `DOCKER-USER` chain. Other programs' settings stay |

## Install

```bash
curl -fsSLO https://github.com/rudrprasad05/spud-router/releases/latest/download/install.sh
sudo bash install.sh              # observe
sudo bash install.sh --managed    # may manage the network, once you confirm it in the panel
```

Open port 8480 on the machine, with `http://` or `https://`. The setup code is in `docker logs spudrouter`.
Running the installer again updates and keeps the mode you chose. `--observe` goes back.

To check the installer first, compare the key with this fingerprint
(`openssl pkey -pubin -in release.pub -outform DER | sha256sum`):
`518699903db657fcd4a35c878c3e031a41a06df304957de96b669444131c71e0`

```bash
base=https://github.com/rudrprasad05/spud-router/releases/latest/download
curl -fsSL --remote-name-all $base/install.sh $base/install.sh.sig $base/release.pub
base64 -d install.sh.sig > sig
openssl pkeyutl -verify -pubin -inkey release.pub -rawin -in install.sh -sigfile sig
```

## Forgotten password

```bash
sudo docker exec spudrouter spudrouter reset-password
sudo docker restart spudrouter
sudo docker logs spudrouter | grep "Setup code" | tail -n 1
```

Routing continues meanwhile.

## Give the network back

Switch to observe mode in the panel. If the panel cannot be reached, run this on the machine:

```bash
cd /opt/spudrouter
sudo docker compose stop
sudo docker compose run --rm spudrouter release
sudo docker compose start     # optional: keeps watching, changes nothing
```

The configuration stays, so you can take over again later.

## Uninstall

```bash
sudo bash install.sh --uninstall
```

It gives the network back first, and removes nothing if that fails. It then tells you how to delete your settings.

## Development

Go 1.26 (downloaded by `make` if yours is older), Node 24, `nft`, `dnsmasq`, `tc`. Nothing here needs root or touches your own network.

```bash
make setup
make check test    # static checks, unit tests, updater tests
make test-net      # real routing between simulated machines, in private namespaces
make build
```

The pictures come from `PICTURES=/tmp/pictures ONLY=demo scripts/test-netns.sh`, which needs Chrome.

See [docs/architecture.md](docs/architecture.md), [docs/api.md](docs/api.md), [docs/release-process.md](docs/release-process.md),
[CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md) and [CHANGELOG.md](CHANGELOG.md).
