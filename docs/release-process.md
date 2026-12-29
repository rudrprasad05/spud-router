# Release process

## Once

1. Create the GitHub repository `spud-router`. If you choose another name, change it in `deploy/spudrouter-update` and `README.md`.
2. Run `scripts/release/keygen.sh /safe/path/spudrouter-release.key` and commit `deploy/release.pub`.
3. In the repository settings, create the environment `release`, limit it to tags `v*`, and add the private key as the secret `RELEASE_SIGNING_KEY`.
4. Add rules so only you can push to `main` and create tags. Anyone who can push a tag can ship code to your router. For a second lock, make yourself a required reviewer of the environment `release`: then every signature waits for your click.
5. After the first release, make the package `spud-router` public under Packages. Routers download it without signing in.

## Every release

```bash
make check test test-net        # GitHub does not check pushes to main
git push origin main
git tag v0.2.1 && git push origin v0.2.1
```

Only a tag of the form `v0.0.0` starts GitHub Actions. If a check fails, nothing is published.

The workflow runs all checks on amd64 and arm64, including an update from the newest release, and scans
the image. One job builds and pushes the image. Another, which runs no code of other projects, holds the
key, signs a manifest that names the image and the host files by their digests, and publishes.

The image contains `dnsmasq` and `nftables` from Alpine. Release at least every three months, even
without changes of your own, so their fixes reach the routers. The manifest says by when a new release
is due (120 days). After that the panels show a warning, because somebody could be holding updates back.

## What a router does with it

A systemd timer on the host runs `/opt/spudrouter/spudrouter-update` every hour. It

1. verifies the signature with the key from the installation, and checks the form;
2. refuses anything older than the installed version;
3. downloads the image by digest and restarts the container;
4. waits up to 90 seconds for a healthy container that reports the new version;
5. otherwise starts the old version again, with its files, and holds the failed one back.

Healthy means that the firewall, routes, queues, DHCP and DNS are in place, not only that the program runs.
A router that was unhealthy before the update keeps the new version, because that may be the fix. The
panel shows failed, held and overdue updates.

The updater runs on the host because a container that can replace itself needs the Docker socket,
which is the same as root on the machine.

Since v0.2.1 a release also updates the compose files, the updater and the services in `/opt/spudrouter`.
Your choices in `.env` stay. Older installations need the new `install.sh` once.
