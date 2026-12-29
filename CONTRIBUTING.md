# Contributing

```bash
make setup
make check test test-net
make image && scripts/test-image.sh
```

None of it needs root on your machine or touches your network.

- A bug fix comes with a test that fails without it. Ways in or ways to break the router go into `scripts/test-guard.sh`.
- If the generated ruleset changes on purpose, run `go test ./internal/render -update` and explain the difference.
- Everything that reaches `nft`, `dnsmasq` or `tc` is validated in `internal/config` first.
- Never commit real hardware addresses, names or public addresses. `make check` looks for them. Use `02:00:…` and the documentation ranges.
- Write for a person who runs a home network, not for a network engineer.
