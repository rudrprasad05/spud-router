# spudrouter

Turns a Linux machine you already use, such as a Raspberry Pi, into a router. It runs in one
Docker container next to everything else on the machine. There is nothing to flash.

**Status:** v0.1. Tested in simulated networks, not yet on real hardware.

## What it does

- **Network cards** appear by themselves. A role (Internet, LAN) belongs to the card's hardware address, so it survives a different USB port or name.
- **Devices** appear by themselves, with maker, name, addresses and traffic. Devices behind a Wi-Fi repeater are kept apart.
- **Networks and VLANs**, each with an access level: everything, internet only (guests), or nothing (cameras).
- **DHCP and DNS** built in, or left to Technitium, Pi-hole or another server. It looks for other DHCP servers before it starts its own.
- **Reserved addresses, port forwards, blocked devices.**
- **Monitoring:** traffic per card and device, latency, packet loss, connections, activity log.
- **Changes that undo themselves.** You see the exact plan first. After applying you have 60 seconds to confirm, or the old configuration returns, also after a crash or power cut.

## Two modes

| Mode | Container permission | Effect |
| --- | --- | --- |
| Observe (default) | no `NET_ADMIN` | Watches only. The kernel refuses any change |
| Managed | `NET_ADMIN` | Owns one nftables table, plus the VLANs and addresses it added. Everything else on the host stays |

## Install

```bash
curl -fsSLO https://github.com/rudrprasad05/spud-router/releases/latest/download/install.sh
sudo bash install.sh              # observe
sudo bash install.sh --managed    # may manage the network, once you confirm it in the panel
```

Open port 8480 on the machine. The setup code is in `docker logs spudrouter`.

## Development

Go 1.26 (downloaded by `make` if yours is older), Node 24, `nft`, `dnsmasq`. Nothing here needs root or touches your own network.

```bash
make setup
make check test    # static checks, unit tests, updater tests
make test-net      # real routing between simulated machines, in private namespaces
make build
```

See [docs/architecture.md](docs/architecture.md) and [docs/release-process.md](docs/release-process.md).
