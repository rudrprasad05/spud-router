# Release process

## Once

1. Create the GitHub repository `spud-router`. If you choose another name, change it in `deploy/spudrouter-update` and `README.md`.
2. Run `scripts/release/keygen.sh /safe/path/spudrouter-release.key` and commit `deploy/release.pub`.
3. In the repository settings, create the environment `release`, limit it to tags `v*`, and add the private key as the secret `RELEASE_SIGNING_KEY`.
4. Add rules so only you can push to `main` and create tags. Anyone who can push a tag can ship code to your router.
5. After the first release, make the package `spud-router` public under Packages. Routers download it without signing in.

## Every release

```bash
make check test test-net        # GitHub does not check pushes to main
git push origin main
git tag v0.2.0 && git push origin v0.2.0
```

Only a tag of the form `v0.0.0` starts GitHub Actions. If a check fails, nothing is published.

The workflow runs all checks, builds the image for amd64 and arm64, signs a manifest that names the
image by its digest, and publishes the release.

## What a router does with it

A systemd timer on the host runs `/opt/spudrouter/spudrouter-update` every hour. It

1. verifies the signature with the key from the installation, and checks form and expiry;
2. refuses anything older than the installed version;
3. downloads the image by digest and restarts the container;
4. waits up to 90 seconds for a healthy container that reports the new version;
5. otherwise starts the old version again and holds the failed one back.

The updater runs on the host because a container that can replace itself needs the Docker socket,
which is the same as root on the machine.

Updates never change the compose files, the updater, or the container's permissions. If a release
needs that, run its `install.sh` again.
