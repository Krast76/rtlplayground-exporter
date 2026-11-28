package collector

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/Krast76/rtlplayground-exporter/internal/fakeswitch"
	"github.com/Krast76/rtlplayground-exporter/internal/rtl"
)

const testPassword = "test-password"

func newRegistry(t *testing.T, target, password string) *prometheus.Registry {
	t.Helper()
	c, err := rtl.NewClient(target, password, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewPedanticRegistry()
	reg.MustRegister(New(c, 10*time.Second, slog.New(slog.NewTextHandler(io.Discard, nil))))
	return reg
}

// withSFP returns ports.json with a DOM-capable module on the SFP port.
func withSFP(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/ports.json")
	if err != nil {
		t.Fatal(err)
	}
	var ports []map[string]any
	if err := json.Unmarshal(b, &ports); err != nil {
		t.Fatal(err)
	}
	for _, p := range ports {
		if p["isSFP"] == true {
			p["enabled"] = true
			p["sfp_vendor"] = "ACME "
			p["sfp_model"] = "SFP-10G-LR"
			p["sfp_serial"] = "SN123"
			p["sfp_options"] = "0x40"
			p["sfp_state"] = "0x00"
			p["sfp_los"] = "0"
			p["sfp_temp"], p["sfp_temp_cal"] = "0x1980", "0x01000000"
			p["sfp_vcc"], p["sfp_vcc_cal"] = "0x8102", "0x01000000"
			p["sfp_txbias"], p["sfp_txbias_cal"] = "0x1388", "0x01000000"
			p["sfp_txpower"], p["sfp_txpower_cal"] = "0x1388", "0x0200ffff"
			p["sfp_rxpower"], p["sfp_rxpower_cal"] = "0x1388", "0x0000000000000000000000003f80000041200000"
		}
	}
	out, _ := json.Marshal(ports)
	return out
}

func TestCollectFromFixtures(t *testing.T) {
	sw := fakeswitch.New("../../testdata", testPassword)
	defer sw.Close()
	sw.Override("/ports.json", withSFP(t))
	reg := newRegistry(t, sw.URL, testPassword)

	// Pedantic registry: fails on inconsistent label sets / help strings.
	n, err := testutil.GatherAndCount(reg)
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	if n < 1000 {
		t.Errorf("only %d series", n)
	}

	expected := `
# HELP rtlplayground_up Whether the switch could be reached and authenticated (1) or not (0).
# TYPE rtlplayground_up gauge
rtlplayground_up 1
# HELP rtlplayground_uptime_seconds Time since the switch booted.
# TYPE rtlplayground_uptime_seconds gauge
rtlplayground_uptime_seconds 840
# HELP rtlplayground_chip_temperature_celsius Switch ASIC temperature.
# TYPE rtlplayground_chip_temperature_celsius gauge
rtlplayground_chip_temperature_celsius 45.1
# HELP rtlplayground_port_link_speed_bps Negotiated link speed in bits per second (0 when down).
# TYPE rtlplayground_port_link_speed_bps gauge
rtlplayground_port_link_speed_bps{port="1"} 2.5e+09
rtlplayground_port_link_speed_bps{port="2"} 1e+09
rtlplayground_port_link_speed_bps{port="3"} 1e+08
rtlplayground_port_link_speed_bps{port="4"} 0
rtlplayground_port_link_speed_bps{port="5"} 0
rtlplayground_port_link_speed_bps{port="6"} 0
rtlplayground_port_link_speed_bps{port="7"} 0
rtlplayground_port_link_speed_bps{port="8"} 0
rtlplayground_port_link_speed_bps{port="9"} 0
# HELP rtlplayground_port_sfp_temperature_celsius SFP module temperature.
# TYPE rtlplayground_port_sfp_temperature_celsius gauge
rtlplayground_port_sfp_temperature_celsius{port="9"} 25.5
# HELP rtlplayground_port_sfp_info Information about the inserted SFP module.
# TYPE rtlplayground_port_sfp_info gauge
rtlplayground_port_sfp_info{model="SFP-10G-LR",port="9",serial="SN123",vendor="ACME"} 1
# HELP rtlplayground_vlan_port_member Port membership of a VLAN.
# TYPE rtlplayground_vlan_port_member gauge
rtlplayground_vlan_port_member{mode="untagged",port="1",vid="1"} 1
rtlplayground_vlan_port_member{mode="untagged",port="2",vid="1"} 1
rtlplayground_vlan_port_member{mode="untagged",port="3",vid="1"} 1
rtlplayground_vlan_port_member{mode="untagged",port="4",vid="1"} 1
rtlplayground_vlan_port_member{mode="untagged",port="5",vid="1"} 1
rtlplayground_vlan_port_member{mode="untagged",port="6",vid="1"} 1
rtlplayground_vlan_port_member{mode="untagged",port="7",vid="1"} 1
rtlplayground_vlan_port_member{mode="untagged",port="8",vid="1"} 1
rtlplayground_vlan_port_member{mode="untagged",port="9",vid="1"} 1
`
	names := []string{
		"rtlplayground_up", "rtlplayground_uptime_seconds", "rtlplayground_chip_temperature_celsius",
		"rtlplayground_port_link_speed_bps", "rtlplayground_port_sfp_temperature_celsius",
		"rtlplayground_port_sfp_info", "rtlplayground_vlan_port_member",
	}
	if err := testutil.GatherAndCompare(reg, strings.NewReader(expected), names...); err != nil {
		t.Error(err)
	}

	// Every sub-collector must succeed against real fixtures.
	mfs, _ := reg.Gather()
	seen := map[string]bool{}
	for _, mf := range mfs {
		seen[mf.GetName()] = true
		if mf.GetName() == "rtlplayground_scrape_collector_success" {
			for _, m := range mf.GetMetric() {
				if m.GetGauge().GetValue() != 1 {
					t.Errorf("collector failed: %v", m.GetLabel())
				}
			}
		}
	}
	for _, want := range []string{
		"rtlplayground_port_interface_in_octets_total",
		"rtlplayground_port_tx_ether_pkts_over_1518_octets_total",
		"rtlplayground_port_rx_good_packets_total",
		"rtlplayground_stp_port_state",
		"rtlplayground_stp_port_bpdu_received_total",
		"rtlplayground_port_storm_control_enabled",
		"rtlplayground_lag_info",
		"rtlplayground_port_eee_active",
		"rtlplayground_port_isolation_allowed",
		"rtlplayground_mirror_enabled",
		"rtlplayground_lldp_enabled",
		"rtlplayground_port_sfp_rx_power_dbm",
	} {
		if !seen[want] {
			t.Errorf("missing metric %s", want)
		}
	}
}

func TestCollectDown(t *testing.T) {
	sw := fakeswitch.New("../../testdata", testPassword)
	defer sw.Close()
	reg := newRegistry(t, sw.URL, "wrong")
	expected := `
# HELP rtlplayground_up Whether the switch could be reached and authenticated (1) or not (0).
# TYPE rtlplayground_up gauge
rtlplayground_up 0
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(expected), "rtlplayground_up"); err != nil {
		t.Error(err)
	}
}
