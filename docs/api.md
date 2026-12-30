# API

Everything the panel does goes through this API. Create a key in the panel under **Alerts & access**.
A key either only reads, or reads and changes. Send it as a bearer token:

```bash
curl -H "Authorization: Bearer spud_…" http://192.168.1.1:8480/api/devices
```

Use HTTPS (same port) when the request crosses a network you do not trust. Requests from the internet
side are refused, with or without a key. No key can read or change notifications, public names, other
keys, the password or update times, add a VPN provider, see what a device connects to, or record traffic.

| Request | Result |
| --- | --- |
| `GET /api/status` | Version, mode, health, latency |
| `GET /api/devices` | Devices with addresses, state and traffic |
| `GET /api/wan` | Internet connections, and which one is in use |
| `POST /api/wan/select` | `{"mac":"…"}` uses this connection, `{"mac":""}` returns to automatic |
| `GET /api/traffic?range=30d` | Speed of each card: `10m`, `24h` or `30d` |
| `GET /api/usage?days=30` | Data per day, connection and device |
| `GET /api/pauses` | What has no internet now, by hand and in total |
| `POST /api/pause` | `{"target":"device:<id>","minutes":60}`, or `"resume":true`. A network is `network:<id>`. Zero minutes is until resumed |
| `POST /api/devices/accept` | `{"ids":["…"],"known":true}` |
| `POST /api/tools/wake` | `{"id":"<device>"}` |
| `GET /api/vpn` | Remote devices: last contact and traffic |
| `GET /api/filter` | Block lists: size, last download, errors |
| `GET /api/shield` | Address lists and countries: size, last download, packets stopped |
| `POST /api/ports/close` | `{"proto":"tcp","port":3074}` closes a port that a device opened |
| `GET /api/exposure` | What the internet can reach |
| `GET /api/config` | The configuration |
| `POST /api/plan` | Checks a complete configuration, changes nothing |
| `POST /api/apply`, then `POST /api/confirm` | Makes it live. Without the second call it undoes itself |

## Home Assistant

```yaml
rest_command:
  pause_kids:
    url: http://192.168.1.1:8480/api/pause
    method: post
    headers: { Authorization: !secret spudrouter_key }   # "Bearer spud_…"
    content_type: application/json
    payload: '{"target":"network:kids","minutes":60}'

binary_sensor:
  - platform: rest
    name: Internet
    resource: http://192.168.1.1:8480/api/wan
    headers: { Authorization: !secret spudrouter_key }
    value_template: "{{ value_json | selectattr('active') | map(attribute='internet') | first }}"
```

## Prometheus

```yaml
scrape_configs:
  - job_name: spudrouter
    authorization: { credentials: spud_… }
    static_configs: [{ targets: ["192.168.1.1:8480"] }]
```

`/metrics` has the state, plan and data use of each connection, latency, and traffic per card and device.
