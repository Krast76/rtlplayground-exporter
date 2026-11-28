// Package collector exposes RTLPlayground switch data as Prometheus metrics.
package collector

import (
	"context"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/Krast76/rtlplayground-exporter/internal/rtl"
)

const namespace = "rtlplayground"

// Collector scrapes a switch on every Prometheus collection. It is an
// "unchecked" collector: metric names for MIB counters are derived at runtime.
type Collector struct {
	client  *rtl.Client
	timeout time.Duration
	logger  *slog.Logger
}

// New returns a Collector for client. timeout bounds a whole scrape.
func New(client *rtl.Client, timeout time.Duration, logger *slog.Logger) *Collector {
	return &Collector{client: client, timeout: timeout, logger: logger}
}

// Describe intentionally sends nothing (unchecked collector).
func (c *Collector) Describe(chan<- *prometheus.Desc) {}

type emitter struct {
	ch chan<- prometheus.Metric
}

func (e emitter) emit(name, help string, typ prometheus.ValueType, value float64, labels prometheus.Labels) {
	names := make([]string, 0, len(labels))
	for k := range labels {
		names = append(names, k)
	}
	sort.Strings(names)
	values := make([]string, 0, len(labels))
	for _, k := range names {
		values = append(values, labels[k])
	}
	desc := prometheus.NewDesc(prometheus.BuildFQName(namespace, "", name), help, names, nil)
	m, err := prometheus.NewConstMetric(desc, typ, value, values...)
	if err != nil {
		return
	}
	e.ch <- m
}

func (e emitter) gauge(name, help string, v float64, l prometheus.Labels) {
	e.emit(name, help, prometheus.GaugeValue, v, l)
}

func (e emitter) counter(name, help string, v float64, l prometheus.Labels) {
	e.emit(name, help, prometheus.CounterValue, v, l)
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func port(p int) prometheus.Labels { return prometheus.Labels{"port": strconv.Itoa(p)} }

func withPort(p int, kv ...string) prometheus.Labels {
	l := port(p)
	for i := 0; i+1 < len(kv); i += 2 {
		l[kv[i]] = kv[i+1]
	}
	return l
}

// Collect implements prometheus.Collector.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	e := emitter{ch: ch}
	start := time.Now()

	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()

	c.client.Lock()
	defer c.client.Unlock()

	// information.json doubles as the reachability/auth probe.
	info, err := c.client.Information(ctx)
	if err != nil {
		c.logger.Error("scrape failed", "target", c.client.Target(), "err", err)
		e.gauge("up", "Whether the switch could be reached and authenticated (1) or not (0).", 0, nil)
		e.gauge("scrape_duration_seconds", "Time taken to scrape the switch.", time.Since(start).Seconds(), nil)
		return
	}
	e.gauge("up", "Whether the switch could be reached and authenticated (1) or not (0).", 1, nil)
	c.collectInfo(e, info)

	steps := []struct {
		name string
		fn   func(context.Context, emitter) error
	}{
		{"ports", c.collectPorts},
		{"bandwidth", c.collectBandwidth},
		{"storm", c.collectStorm},
		{"stp", c.collectSTP},
		{"stpcnt", c.collectSTPCounters},
		{"mirror", c.collectMirror},
		{"lldp", c.collectLLDP},
		{"lag", c.collectLAG},
		{"isolation", c.collectIsolation},
		{"eee", c.collectEEE},
		{"vlan", c.collectVLAN},
	}
	for _, s := range steps {
		err := s.fn(ctx, e)
		if err != nil {
			c.logger.Warn("collector failed", "collector", s.name, "target", c.client.Target(), "err", err)
		}
		e.gauge("scrape_collector_success", "Whether a sub-collector succeeded (1) or not (0).",
			b2f(err == nil), prometheus.Labels{"collector": s.name})
	}
	e.gauge("scrape_duration_seconds", "Time taken to scrape the switch.", time.Since(start).Seconds(), nil)
}

func (c *Collector) collectInfo(e emitter, i rtl.Information) {
	e.gauge("info", "Switch identity and firmware information.", 1, prometheus.Labels{
		"hostname":    i.Hostname,
		"mac_address": i.MACAddress,
		"sw_version":  i.SWVersion,
		"build_date":  i.BuildDate,
		"hw_version":  i.HWVersion,
		"pcb_version": i.PCBVersion,
	})
	e.gauge("network_info", "Management network configuration of the switch.", 1, prometheus.Labels{
		"ip_address":    i.IPAddress,
		"ip_netmask":    i.IPNetmask,
		"ip_gateway":    i.IPGateway,
		"ip_source":     i.IPSource,
		"syslog_server": i.SyslogServer,
	})
	e.gauge("uptime_seconds", "Time since the switch booted.", float64(i.Uptime), nil)
	if v, ok := i.ChipTempCelsius(); ok {
		e.gauge("chip_temperature_celsius", "Switch ASIC temperature.", v, nil)
	}
	if v, ok := i.FlashSizeBytes(); ok {
		e.gauge("flash_size_bytes", "Size of the SPI flash.", v, nil)
	}
	e.gauge("session_timeout_seconds", "Web session idle timeout.", float64(i.SessionTimeout), nil)
}

func (c *Collector) collectPorts(ctx context.Context, e emitter) error {
	ports, err := c.client.Ports(ctx)
	if err != nil {
		return err
	}
	traffic, err := c.client.Traffic(ctx)
	if err != nil {
		return err
	}

	for _, p := range ports {
		typ := "rj45"
		if p.IsSFP {
			typ = "sfp"
		}
		e.gauge("port_info", "Static port information.", 1, withPort(p.Port, "name", p.Name, "type", typ))
		e.gauge("port_enabled", "Whether the port is administratively enabled.", b2f(p.Enabled), port(p.Port))
		e.gauge("port_mtu_bytes", "Configured maximum frame size of the port.", float64(p.MTU), port(p.Port))
		for _, a := range p.Advertised {
			e.gauge("port_advertised_mode", "Link modes advertised by the port (1 = advertised).", 1, withPort(p.Port, "mode", a))
		}
		if p.IsSFP {
			c.collectSFP(e, p)
		}
	}

	for _, t := range traffic {
		l := port(t.Port)
		speed := rtl.LinkSpeedBps(t.Link)
		e.gauge("port_link_up", "Whether the port link is up.", b2f(speed > 0), l)
		e.gauge("port_link_speed_bps", "Negotiated link speed in bits per second (0 when down).", speed, l)
		e.counter("port_tx_good_packets_total", "Packets transmitted without error.", float64(t.TxGood), l)
		e.counter("port_tx_bad_packets_total", "Packets transmitted with errors.", float64(t.TxBad), l)
		e.counter("port_rx_good_packets_total", "Packets received without error.", float64(t.RxGood), l)
		e.counter("port_rx_bad_packets_total", "Packets received with errors.", float64(t.RxBad), l)
		e.gauge("port_learned_mac_addresses", "Number of MAC addresses learned on the port.", float64(t.LearnedMACs()), l)
	}

	// Per-port MIB counters: one request per port, sequentially.
	for _, p := range ports {
		words, err := c.client.Counters(ctx, p.Port)
		if err != nil {
			return err
		}
		for _, ctr := range rtl.DecodeCounters(words) {
			e.counter("port_"+ctr.Key+"_total", "MIB counter \""+ctr.Name+"\".", float64(ctr.Value), port(p.Port))
		}
	}
	return nil
}

func (c *Collector) collectSFP(e emitter, p rtl.Port) {
	if p.SFPVendor != "" || p.SFPModel != "" || p.SFPSerial != "" {
		e.gauge("port_sfp_info", "Information about the inserted SFP module.", 1,
			withPort(p.Port, "vendor", strings.TrimSpace(p.SFPVendor), "model", strings.TrimSpace(p.SFPModel), "serial", strings.TrimSpace(p.SFPSerial)))
	}
	if los, ok := p.RxLOSPin(); ok {
		e.gauge("port_sfp_rx_los_pin", "SFP loss-of-signal pin state.", b2f(los), port(p.Port))
	}
	d, ok := p.Diagnostics()
	if !ok {
		return
	}
	l := port(p.Port)
	e.gauge("port_sfp_temperature_celsius", "SFP module temperature.", d.TemperatureC, l)
	e.gauge("port_sfp_voltage_volts", "SFP module supply voltage.", d.VccVolts, l)
	e.gauge("port_sfp_tx_bias_amperes", "SFP laser bias current.", d.TxBiasAmps, l)
	e.gauge("port_sfp_tx_power_watts", "SFP transmit optical power.", d.TxPowerWatts, l)
	e.gauge("port_sfp_rx_power_watts", "SFP receive optical power.", d.RxPowerWatts, l)
	e.gauge("port_sfp_tx_power_dbm", "SFP transmit optical power in dBm.", dBm(d.TxPowerWatts), l)
	e.gauge("port_sfp_rx_power_dbm", "SFP receive optical power in dBm.", dBm(d.RxPowerWatts), l)
	e.gauge("port_sfp_tx_fault", "SFP transmitter fault flag.", b2f(d.TxFault), l)
	e.gauge("port_sfp_tx_disabled", "SFP transmitter disabled flag.", b2f(d.TxDisabled), l)
	e.gauge("port_sfp_rx_los", "SFP loss-of-signal flag reported by the module.", b2f(d.RxLOS), l)
}

// dBm mirrors the web UI (floor at 0.1 µW = -40 dBm).
func dBm(watts float64) float64 {
	mw := watts * 1000
	return 10 * math.Log10(math.Max(mw, 1e-4))
}

func (c *Collector) collectBandwidth(ctx context.Context, e emitter) error {
	bw, err := c.client.Bandwidth(ctx)
	if err != nil {
		return err
	}
	for _, b := range bw {
		e.gauge("port_ingress_rate_limit_enabled", "Whether ingress rate limiting is enabled.", b2f(b.IngressLimited),
			withPort(b.Port, "action", b.IngressAction))
		e.gauge("port_egress_rate_limit_enabled", "Whether egress rate limiting is enabled.", b2f(b.EgressLimited), port(b.Port))
		if b.IngressLimited {
			e.gauge("port_ingress_rate_limit_bps", "Configured ingress rate limit in bits per second.", rtl.BandwidthBps(b.IngressBW), port(b.Port))
		}
		if b.EgressLimited {
			e.gauge("port_egress_rate_limit_bps", "Configured egress rate limit in bits per second.", rtl.BandwidthBps(b.EgressBW), port(b.Port))
		}
	}
	return nil
}

func (c *Collector) collectStorm(ctx context.Context, e emitter) error {
	storm, err := c.client.Storm(ctx)
	if err != nil {
		return err
	}
	for _, s := range storm {
		for _, r := range []struct {
			typ  string
			rule rtl.StormRule
		}{{"broadcast", s.Bcast}, {"multicast", s.Mcast}, {"unknown_unicast", s.Ucast}, {"unknown_multicast", s.UMcast}} {
			e.gauge("port_storm_control_enabled", "Whether storm control is enabled for this traffic type.", b2f(r.rule.Enabled),
				withPort(s.Port, "traffic", r.typ))
			if r.rule.Enabled {
				e.gauge("port_storm_control_rate", "Configured storm control rate (see unit label).", float64(r.rule.Rate),
					withPort(s.Port, "traffic", r.typ, "unit", r.rule.Unit))
			}
		}
	}
	return nil
}

func stpPortLabels(p rtl.STPPort) prometheus.Labels {
	if p.LAG != 0 {
		return prometheus.Labels{"port": "", "lag": strconv.Itoa(p.LAG)}
	}
	return prometheus.Labels{"port": strconv.Itoa(p.Port), "lag": ""}
}

func (c *Collector) collectSTP(ctx context.Context, e emitter) error {
	s, err := c.client.STP(ctx)
	if err != nil {
		return err
	}
	e.gauge("stp_enabled", "Whether spanning tree is enabled.", b2f(s.On), nil)
	e.gauge("stp_info", "Spanning tree configuration.", 1, prometheus.Labels{
		"version":            s.Type,
		"path_cost_standard": s.PathCostStd,
		"bpdu_handling":      s.BPDUHandling,
		"bridge_mac":         s.MyMAC,
		"root_mac":           s.RootMAC,
	})
	e.gauge("stp_bridge_priority", "Bridge priority (multiple of 4096).", float64(s.Prio*4096), nil)
	e.gauge("stp_hello_time_seconds", "Configured hello time.", float64(s.Hello), nil)
	e.gauge("stp_max_age_seconds", "Configured max age.", float64(s.MaxAge), nil)
	e.gauge("stp_forward_delay_seconds", "Configured forward delay.", float64(s.Fwd), nil)
	e.gauge("stp_tx_hold_count", "Configured transmit hold count.", float64(s.TxHold), nil)
	e.gauge("stp_root_max_age_seconds", "Max age in use (from root bridge).", float64(s.RootMaxAge), nil)
	e.gauge("stp_root_forward_delay_seconds", "Forward delay in use (from root bridge).", float64(s.RootFwd), nil)
	e.gauge("stp_root_priority", "Priority of the root bridge.", float64(s.RootPrio), nil)
	e.gauge("stp_root_path_cost", "Path cost to the root bridge.", float64(s.Cost), nil)
	e.gauge("stp_is_root_bridge", "Whether this switch is the root bridge.", b2f(s.WeRoot), nil)
	e.counter("stp_topology_changes_total", "Number of topology changes.", float64(s.TC), nil)
	if s.TC > 0 {
		e.gauge("stp_time_since_topology_change_seconds", "Time since the last topology change.", float64(s.TCSeconds), nil)
	}

	for _, p := range s.Ports {
		l := stpPortLabels(p)
		f := p.Flags
		e.gauge("stp_port_state", "STP port state (0=disabled, 1=blocking, 2=learning, 3=forwarding).", float64(p.State), l)
		e.gauge("stp_port_role", "STP port role (0=none, 1=root, 2=designated, 3=alternate).", float64(p.Role), l)
		e.gauge("stp_port_enabled", "Whether STP is enabled on the port.", b2f(f&rtl.STPFlagEnabled != 0), l)
		e.gauge("stp_port_admin_edge", "Port is configured as edge port.", b2f(f&rtl.STPFlagAdminEdge != 0), l)
		e.gauge("stp_port_auto_edge", "Port uses automatic edge detection.", b2f(f&rtl.STPFlagAutoEdge != 0), l)
		e.gauge("stp_port_oper_edge", "Port is operating as edge port.", b2f(f&rtl.STPFlagOperEdge != 0), l)
		e.gauge("stp_port_bpdu_guard", "BPDU guard is enabled.", b2f(f&rtl.STPFlagBPDUGuard != 0), l)
		e.gauge("stp_port_root_guard", "Root guard is enabled.", b2f(f&rtl.STPFlagRootGuard != 0), l)
		e.gauge("stp_port_bpdu_filter", "BPDU filter is enabled.", b2f(f&rtl.STPFlagFilter != 0), l)
		e.gauge("stp_port_guard_tripped", "A guard has tripped and the port is blocked.", b2f(f&rtl.STPFlagTripped != 0), l)
		e.gauge("stp_port_path_cost", "Configured port path cost (0 = automatic).", float64(p.PathCost), l)
		e.gauge("stp_port_priority", "Port priority.", float64(p.Prio), l)
		e.gauge("stp_port_link_up", "Link state as seen by STP.", b2f(p.Link != 0), l)
		e.gauge("stp_port_legacy_stp", "Port has fallen back to legacy STP.", b2f(p.Legacy != 0), l)
		e.gauge("stp_port_point_to_point_mode", "P2P setting (0=auto, 1=on, 2=off).", float64(p.P2P), l)
		e.gauge("stp_port_designated_cost", "Designated root path cost.", float64(p.DesignatedCost), l)
	}
	return nil
}

func (c *Collector) collectSTPCounters(ctx context.Context, e emitter) error {
	s, err := c.client.STPCounters(ctx)
	if err != nil {
		return err
	}
	for _, p := range s.Ports {
		v, ok := p.Decode()
		if !ok {
			continue
		}
		l := stpPortLabels(rtl.STPPort{Port: p.Port, LAG: p.LAG})
		e.counter("stp_port_bpdu_received_total", "BPDUs received.", float64(v.BPDURx), l)
		e.counter("stp_port_bpdu_sent_total", "BPDUs sent.", float64(v.BPDUTx), l)
		e.counter("stp_port_tc_received_total", "Topology change notifications received.", float64(v.TCRx), l)
		e.counter("stp_port_tc_sent_total", "Topology change notifications sent.", float64(v.TCTx), l)
		if v.BPDURx > 0 && s.Hz > 0 {
			e.gauge("stp_port_last_bpdu_age_seconds", "Time since the last BPDU was received (saturates at 65535 ticks).",
				float64(v.AgeTicks)/float64(s.Hz), l)
		}
	}
	return nil
}

func (c *Collector) collectMirror(ctx context.Context, e emitter) error {
	m, err := c.client.Mirror(ctx)
	if err != nil {
		return err
	}
	e.gauge("mirror_enabled", "Whether port mirroring is enabled.", b2f(m.Enabled), nil)
	e.gauge("mirror_destination_port", "Port receiving mirrored traffic.", float64(m.MirrorPort), nil)
	for _, p := range m.MirrorRx {
		e.gauge("mirror_source", "Port mirrored in the given direction.", 1, withPort(p, "direction", "rx"))
	}
	for _, p := range m.MirrorTx {
		e.gauge("mirror_source", "Port mirrored in the given direction.", 1, withPort(p, "direction", "tx"))
	}
	return nil
}

func (c *Collector) collectLLDP(ctx context.Context, e emitter) error {
	l, err := c.client.LLDP(ctx)
	if err != nil {
		return err
	}
	e.gauge("lldp_enabled", "Whether LLDP is enabled.", b2f(l.On), nil)
	for _, p := range l.PortStatus {
		e.gauge("lldp_port_permitted", "Whether LLDP is permitted on the port.", b2f(p.Permitted), port(p.Port))
	}
	return nil
}

func (c *Collector) collectLAG(ctx context.Context, e emitter) error {
	l, err := c.client.LAG(ctx)
	if err != nil {
		return err
	}
	for _, g := range l.LAGs {
		id := strconv.Itoa(g.Num + 1) // UI numbers LAGs from 1
		e.gauge("lag_info", "Link aggregation group configuration.", 1, prometheus.Labels{"lag": id, "type": g.Type, "hash": g.Hash})
		e.gauge("lag_members", "Number of member ports in the LAG.", float64(len(g.Members)), prometheus.Labels{"lag": id})
		for _, p := range g.Members {
			e.gauge("lag_member", "Port is a member of the LAG.", 1, withPort(p, "lag", id))
		}
	}
	for _, p := range l.Ports {
		if p.LAG == 255 {
			continue
		}
		lb := withPort(p.Port, "lag", strconv.Itoa(p.LAG+1))
		e.gauge("port_lacp_actor_state", "LACP actor state bitmap.", float64(p.ActorState), lb)
		e.gauge("port_lacp_partner_state", "LACP partner state bitmap.", float64(p.PartnerState), lb)
		e.gauge("port_lacp_rx_state", "LACP receive machine state.", float64(p.RxState), lb)
		e.counter("port_lacp_pdus_received_total", "LACPDUs received.", float64(p.RxLACPDUs), lb)
		e.gauge("port_lacp_partner_info", "LACP partner system.", 1, withPort(p.Port, "lag", strconv.Itoa(p.LAG+1), "partner_system", p.PartnerSys))
	}
	return nil
}

func (c *Collector) collectIsolation(ctx context.Context, e emitter) error {
	iso, err := c.client.Isolation(ctx)
	if err != nil {
		return err
	}
	for _, i := range iso {
		e.gauge("port_isolation_allowed_ports", "Number of ports (including CPU port 0) this port may forward to.", float64(len(i.Allow)), port(i.Port))
		for _, a := range i.Allow {
			e.gauge("port_isolation_allowed", "Port may forward traffic to peer port (0 = CPU).", 1, withPort(i.Port, "peer", strconv.Itoa(a)))
		}
	}
	return nil
}

func (c *Collector) collectEEE(ctx context.Context, e emitter) error {
	eee, err := c.client.EEE(ctx)
	if err != nil {
		return err
	}
	for _, p := range eee {
		if p.Active != nil {
			e.gauge("port_eee_active", "Whether Energy Efficient Ethernet is active on the link.", b2f(*p.Active), port(p.Port))
		}
		for _, s := range p.Advertised {
			e.gauge("port_eee_advertised", "EEE speeds advertised by the port.", 1, withPort(p.Port, "speed", s))
		}
		for _, s := range p.LinkPartner {
			e.gauge("port_eee_link_partner", "EEE speeds advertised by the link partner.", 1, withPort(p.Port, "speed", s))
		}
	}
	return nil
}

func (c *Collector) collectVLAN(ctx context.Context, e emitter) error {
	list, err := c.client.VLANList(ctx)
	if err != nil {
		return err
	}
	e.gauge("vlan_management_vid", "VLAN used for switch management.", float64(list.Mgmt), nil)
	e.gauge("vlans", "Number of configured VLANs.", float64(len(list.VLAN)), nil)
	for _, v := range list.VLAN {
		vid := strconv.Itoa(v.ID)
		d, err := c.client.VLAN(ctx, v.ID)
		if err != nil {
			return err
		}
		name := d.Name
		if name == "" {
			name = v.Name
		}
		e.gauge("vlan_info", "Configured VLAN.", 1, prometheus.Labels{"vid": vid, "name": name})
		for _, p := range d.Untagged {
			e.gauge("vlan_port_member", "Port membership of a VLAN.", 1, withPort(p, "vid", vid, "mode", "untagged"))
		}
		for _, p := range d.Tagged {
			e.gauge("vlan_port_member", "Port membership of a VLAN.", 1, withPort(p, "vid", vid, "mode", "tagged"))
		}
		for _, p := range d.PVID {
			e.gauge("port_pvid", "Port VLAN ID (native VLAN) of the port.", float64(v.ID), port(p))
		}
	}
	return nil
}
