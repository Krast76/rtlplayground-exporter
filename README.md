# rtlplayground-exporter

[![CI](https://github.com/Krast76/rtlplayground-exporter/actions/workflows/ci.yml/badge.svg)](https://github.com/Krast76/rtlplayground-exporter/actions/workflows/ci.yml)
[![Docker](https://github.com/Krast76/rtlplayground-exporter/actions/workflows/docker.yml/badge.svg)](https://github.com/Krast76/rtlplayground-exporter/actions/workflows/docker.yml)

A [Prometheus](https://prometheus.io) exporter for switches running the
[RTLPlayground](https://github.com/logicog/RTLPlayground) open-source firmware
(Realtek RTL8372/RTL8373 based 2.5G/10G switches).

It logs into the switch web interface and turns everything the JSON API exposes
into metrics: system information, link state, per-port packet counters, the
full RMON/MIB counter set, SFP digital diagnostics, spanning tree, LAG/LACP,
VLANs, storm control, bandwidth limits, EEE, port isolation, mirroring and LLDP.

The exporter is **read-only**: it only issues `GET` requests to the `*.json`
endpoints and never calls `/cmd`, `/config`, `/reset` or `/upload`.

## Quick start

### Docker

```sh
docker run -d --name rtlplayground-exporter -p 9877:9877 \
  -e RTL_TARGET=192.168.1.253 \
  -e RTL_PASSWORD='your-switch-password' \
  ghcr.io/krast76/rtlplayground-exporter:latest
```

Using a password file (recommended, e.g. with Docker/Kubernetes secrets):

```sh
docker run -d -p 9877:9877 \
  -e RTL_TARGET=192.168.1.253 \
  -e RTL_PASSWORD_FILE=/run/secrets/rtl_password \
  -v "$PWD/rtl_password:/run/secrets/rtl_password:ro" \
  ghcr.io/krast76/rtlplayground-exporter:latest
```

### docker compose

```yaml
services:
  rtlplayground-exporter:
    image: ghcr.io/krast76/rtlplayground-exporter:latest
    restart: unless-stopped
    ports: ["9877:9877"]
    environment:
      RTL_TARGET: 192.168.1.253
      RTL_PASSWORD_FILE: /run/secrets/rtl_password
    secrets: [rtl_password]

secrets:
  rtl_password:
    file: ./rtl_password
```

### Binary

Download a release from the [releases page](https://github.com/Krast76/rtlplayground-exporter/releases)
or build from source:

```sh
go install github.com/Krast76/rtlplayground-exporter@latest
RTL_TARGET=192.168.1.253 RTL_PASSWORD='your-switch-password' rtlplayground-exporter
```

Then open <http://localhost:9877/metrics>.

## Configuration

Every flag has an environment variable equivalent.

| Flag | Environment | Default | Description |
|---|---|---|---|
| `--rtl.target` | `RTL_TARGET` | *(required)* | Switch address: `host`, `host:port` or `http://host` |
| — | `RTL_PASSWORD` | | Switch web password |
| `--rtl.password-file` | `RTL_PASSWORD_FILE` | | File containing the password (overrides `RTL_PASSWORD`) |
| `--rtl.timeout` | `RTL_TIMEOUT` | `30s` | Timeout for a whole scrape |
| `--rtl.request-timeout` | `RTL_REQUEST_TIMEOUT` | `5s` | Timeout for a single HTTP request to the switch |
| `--web.listen-address` | `RTL_LISTEN_ADDRESS` | `:9877` | Listen address |
| `--web.telemetry-path` | `RTL_TELEMETRY_PATH` | `/metrics` | Metrics path |
| `--log.level` | `RTL_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

The password is deliberately not accepted as a command-line flag, so it does
not show up in `ps` output.

## Prometheus configuration

A scrape walks the whole API one request at a time (about 25 requests, 1-2 s on
a typical switch), because the firmware runs on a small 8051 microcontroller that
serves one connection at a time. A scrape interval of 30 s or more is
recommended.

```yaml
scrape_configs:
  - job_name: rtlplayground
    scrape_interval: 30s
    scrape_timeout: 25s
    static_configs:
      - targets: ["rtlplayground-exporter:9877"]
        labels:
          switch: office
```

Run one exporter per switch.

## How it works

* `POST /login` with the password returns a `session` cookie, which is reused
  across scrapes. When the switch answers `401` (the session expired or the
  switch rebooted), the exporter logs in again transparently. The firmware
  allows several concurrent sessions, so the exporter does not log you out of
  the web UI.
* Requests are strictly sequential, and concurrent scrapes are serialised.
* If the switch is unreachable or the password is wrong, the scrape still
  succeeds with `rtlplayground_up 0`. If one API section fails,
  `rtlplayground_scrape_collector_success{collector="..."}` drops to 0 and the
  rest of the metrics are still exported.

## Metrics

Every metric is prefixed with `rtlplayground_`. Port metrics carry a `port`
label (1-based, like the web UI). Spanning-tree port metrics carry `port` and
`lag` labels (exactly one of them is set).

### Exporter and system

| Metric | Labels | Description |
|---|---|---|
| `up` | | 1 if the switch was reached and authenticated |
| `scrape_duration_seconds` | | Time taken to scrape the switch |
| `scrape_collector_success` | `collector` | Whether each API section was scraped successfully |
| `info` | `hostname`, `mac_address`, `sw_version`, `build_date`, `hw_version`, `pcb_version` | Switch identity |
| `network_info` | `ip_address`, `ip_netmask`, `ip_gateway`, `ip_source`, `syslog_server` | Management network |
| `uptime_seconds` | | Time since boot |
| `chip_temperature_celsius` | | ASIC temperature |
| `flash_size_bytes` | | SPI flash size |
| `session_timeout_seconds` | | Web session idle timeout |

### Ports and traffic

| Metric | Labels | Description |
|---|---|---|
| `port_info` | `port`, `name`, `type` (`rj45`/`sfp`) | Static port information |
| `port_enabled` | `port` | Port administratively enabled |
| `port_link_up` | `port` | Link is up |
| `port_link_speed_bps` | `port` | Negotiated speed in bit/s (0 when down) |
| `port_advertised_mode` | `port`, `mode` | Advertised link modes |
| `port_mtu_bytes` | `port` | Maximum frame size |
| `port_learned_mac_addresses` | `port` | MAC addresses learned on the port |
| `port_{tx,rx}_{good,bad}_packets_total` | `port` | Good/bad packet counters |

### MIB counters

All 89 hardware MIB counters shown in the web UI's *Statistics → Details* view
are exported as `rtlplayground_port_<counter>_total{port}`. The name is derived
from the UI label (lowercase, non-alphanumeric characters become `_`, `>`
becomes `over`). For example:

| Metric | UI label |
|---|---|
| `port_interface_in_octets_total` | Interface in Octets |
| `port_interface_out_octets_total` | Interface out Octets |
| `port_interface_in_unicast_pkts_total` | Interface in Unicast Pkts |
| `port_interface_out_discards_total` | Interface out discards |
| `port_802_1d_tp_port_in_discards_total` | 802.1d Tp Port in discards |
| `port_802_3_symbol_errors_total` | 802.3 Symbol errors |
| `port_802_3_in_pause_frames_total` | 802.3 In Pause frames |
| `port_rx_ether_crc_align_errors_total` | RX Ether CRC Align errors |
| `port_rx_ether_pkts_64_octets_total` … `port_rx_ether_pkts_over_1518_octets_total` | Frame size histogram |
| `port_egress_queue_0_dropped_pkts_total` … `port_egress_queue_7_out_pkts_total` | Per-queue egress counters |
| `port_rx_mac_discards_total` | RX MAC Discards |

Example query for traffic in bit/s:

```promql
rate(rtlplayground_port_interface_in_octets_total[5m]) * 8
```

### SFP modules (only when a module is inserted)

| Metric | Labels | Description |
|---|---|---|
| `port_sfp_info` | `port`, `vendor`, `model`, `serial` | Module identification |
| `port_sfp_temperature_celsius` | `port` | Module temperature |
| `port_sfp_voltage_volts` | `port` | Supply voltage |
| `port_sfp_tx_bias_amperes` | `port` | Laser bias current |
| `port_sfp_{tx,rx}_power_watts` | `port` | Optical power |
| `port_sfp_{tx,rx}_power_dbm` | `port` | Optical power in dBm |
| `port_sfp_tx_fault`, `port_sfp_tx_disabled`, `port_sfp_rx_los` | `port` | Module status flags |
| `port_sfp_rx_los_pin` | `port` | Loss-of-signal pin state |

Diagnostics are decoded with the SFF-8472 external calibration, exactly as the
web UI does, and are only present for modules that implement digital
diagnostics.

### Spanning tree

| Metric | Labels | Description |
|---|---|---|
| `stp_enabled` | | Spanning tree enabled |
| `stp_info` | `version`, `path_cost_standard`, `bpdu_handling`, `bridge_mac`, `root_mac` | Configuration |
| `stp_bridge_priority`, `stp_root_priority` | | Bridge / root priority |
| `stp_is_root_bridge` | | This switch is root |
| `stp_root_path_cost` | | Cost to root |
| `stp_hello_time_seconds`, `stp_max_age_seconds`, `stp_forward_delay_seconds`, `stp_tx_hold_count` | | Configured timers |
| `stp_root_max_age_seconds`, `stp_root_forward_delay_seconds` | | Timers in use |
| `stp_topology_changes_total` | | Topology changes |
| `stp_time_since_topology_change_seconds` | | Age of the last topology change |
| `stp_port_state` | `port`, `lag` | 0 disabled, 1 blocking, 2 learning, 3 forwarding |
| `stp_port_role` | `port`, `lag` | 0 none, 1 root, 2 designated, 3 alternate |
| `stp_port_{enabled,admin_edge,auto_edge,oper_edge,bpdu_guard,root_guard,bpdu_filter,guard_tripped,link_up,legacy_stp}` | `port`, `lag` | Port flags |
| `stp_port_path_cost`, `stp_port_priority`, `stp_port_designated_cost`, `stp_port_point_to_point_mode` | `port`, `lag` | Port parameters |
| `stp_port_bpdu_{received,sent}_total`, `stp_port_tc_{received,sent}_total` | `port`, `lag` | BPDU counters |
| `stp_port_last_bpdu_age_seconds` | `port`, `lag` | Time since the last BPDU |

### Link aggregation

| Metric | Labels | Description |
|---|---|---|
| `lag_info` | `lag`, `type`, `hash` | LAG configuration |
| `lag_members` | `lag` | Number of member ports |
| `lag_member` | `lag`, `port` | Port membership |
| `port_lacp_actor_state`, `port_lacp_partner_state` | `port`, `lag` | LACP state bitmaps |
| `port_lacp_rx_state` | `port`, `lag` | LACP receive machine state |
| `port_lacp_pdus_received_total` | `port`, `lag` | LACPDUs received |
| `port_lacp_partner_info` | `port`, `lag`, `partner_system` | LACP partner |

### VLANs

| Metric | Labels | Description |
|---|---|---|
| `vlans` | | Number of VLANs |
| `vlan_info` | `vid`, `name` | Configured VLANs |
| `vlan_management_vid` | | Management VLAN |
| `vlan_port_member` | `vid`, `port`, `mode` (`tagged`/`untagged`) | Membership |
| `port_pvid` | `port` | Native VLAN of the port |

### Other features

| Metric | Labels | Description |
|---|---|---|
| `port_ingress_rate_limit_enabled` | `port`, `action` | Ingress limiting enabled |
| `port_egress_rate_limit_enabled` | `port` | Egress limiting enabled |
| `port_{ingress,egress}_rate_limit_bps` | `port` | Configured limit (only when enabled) |
| `port_storm_control_enabled` | `port`, `traffic` | Storm control per traffic type |
| `port_storm_control_rate` | `port`, `traffic`, `unit` | Configured storm-control rate |
| `port_eee_active` | `port` | Energy Efficient Ethernet active |
| `port_eee_advertised`, `port_eee_link_partner` | `port`, `speed` | EEE speeds |
| `port_isolation_allowed` | `port`, `peer` | Port may forward to peer (0 = CPU) |
| `port_isolation_allowed_ports` | `port` | Number of allowed peers |
| `mirror_enabled`, `mirror_destination_port` | | Port mirroring |
| `mirror_source` | `port`, `direction` | Mirrored ports |
| `lldp_enabled` | | LLDP enabled |
| `lldp_port_permitted` | `port` | LLDP permitted on the port |

The exporter also exposes `rtlplayground_exporter_build_info` and the
standard Go/process metrics.

## Development

```sh
go test -race ./...
go build .
docker build -t rtlplayground-exporter .
```

The tests run against `internal/fakeswitch`, which serves JSON recorded from a
real switch (`testdata/`) and reproduces its login and session behaviour.

`internal/rtl/mib.go` is generated from the `MIB` table in the firmware's
`app.js`. If a firmware update changes the counter layout, regenerate it from
the new web UI.

### Releasing

Push a `vX.Y.Z` tag. GoReleaser publishes binaries to GitHub Releases, and the
Docker workflow pushes multi-arch images (`linux/amd64`, `linux/arm64`,
`linux/arm/v7`) to `ghcr.io/krast76/rtlplayground-exporter`.

## License

MIT
