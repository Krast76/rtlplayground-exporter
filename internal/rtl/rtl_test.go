package rtl

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/Krast76/rtlplayground-exporter/internal/fakeswitch"
)

const testPassword = "test-password"

func approx(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestParseHex(t *testing.T) {
	for in, want := range map[string]uint64{"0x2a2": 674, "8000": 0x8000, "0x0fffff": 0xfffff, "": 0, "0000": 0} {
		got, err := ParseHex(in)
		if err != nil || got != want {
			t.Errorf("ParseHex(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	var h struct{ A, B, C Hex }
	if err := json.Unmarshal([]byte(`{"A":"0xff","B":"10","C":7}`), &h); err != nil {
		t.Fatal(err)
	}
	if h.A != 255 || h.B != 16 || h.C != 7 {
		t.Errorf("unexpected %+v", h)
	}
}

func TestDecodeCounters(t *testing.T) {
	b, err := os.ReadFile("../../testdata/counters_1.json")
	if err != nil {
		t.Fatal(err)
	}
	var words []Hex
	if err := json.Unmarshal(b, &words); err != nil {
		t.Fatal(err)
	}
	if len(mibLayout) != 52 {
		t.Fatalf("mibLayout has %d words, want 52", len(mibLayout))
	}
	got := map[string]uint64{}
	for _, c := range DecodeCounters(words) {
		if _, dup := got[c.Key]; dup {
			t.Errorf("duplicate counter key %q", c.Key)
		}
		got[c.Key] = c.Value
	}
	// Values cross-checked against the firmware web UI decoding of the fixture.
	want := map[string]uint64{
		"interface_in_octets":            uint64(words[0]),
		"interface_out_octets":           uint64(words[1]),
		"802_1d_tp_port_in_discards":     uint64(words[8]) & 0xffffffff,
		"tx_ether_broadcast_pkts":        uint64(words[14]) >> 32,
		"tx_ether_multicast_pkts":        uint64(words[14]) & 0xffffffff,
		"tx_ether_pkts_over_1518_octets": uint64(words[27]) & 0xffffffff,
		"egress_queue_0_out_pkts":        uint64(words[45]) & 0xffffffff,
		"tx_good_counter":                uint64(words[46]),
		"tx_error_counter_phy":           uint64(words[51]) & 0xffffffff,
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%s = %d (present=%v), want %d", k, g, ok, v)
		}
	}
	// Broadcast/multicast TX in the 32-bit Ether block must equal the 64-bit
	// interface counters: proves the high/low split is right.
	if got["tx_ether_broadcast_pkts"] != got["interface_out_broadcast_pkts"] ||
		got["tx_ether_multicast_pkts"] != got["interface_out_multicast_pkts"] {
		t.Errorf("Ether TX bcast/mcast mismatch: %v", got)
	}
	if len(got) != 89 {
		t.Errorf("decoded %d counters, want 89", len(got))
	}
	valid := regexp.MustCompile(`^[a-z0-9_]+$`)
	for k := range got {
		if !valid.MatchString(k) {
			t.Errorf("invalid key %q", k)
		}
	}
}

func TestSFPDiagnostics(t *testing.T) {
	opt, state := Hex(0x40), Hex(0x86)
	p := Port{
		IsSFP: true, SFPOptions: &opt, SFPState: &state,
		SFPTemp: "0x1980", SFPTempCal: "0x01000000",
		SFPVcc: "0x8102", SFPVccCal: "0x01000000",
		SFPTxBias: "0x1388", SFPTxBiasCal: "0x01000000",
		SFPTxPower: "0x1388", SFPTxPowerCal: "0x0200ffff",
		SFPRxPower: "0x1388", SFPRxPowerCal: "0x0000000000000000000000003f80000041200000",
	}
	d, ok := p.Diagnostics()
	if !ok {
		t.Fatal("expected diagnostics")
	}
	// Expected values computed independently (Python, SFF-8472 formulas).
	approx(t, "temp", d.TemperatureC, 25.5)
	approx(t, "vcc", d.VccVolts, 3.3026)
	approx(t, "bias", d.TxBiasAmps, 0.01)
	approx(t, "tx", d.TxPowerWatts, 0.0009999)
	approx(t, "rx", d.RxPowerWatts, 0.000501)
	if !d.TxFault || !d.TxDisabled || !d.RxLOS {
		t.Errorf("flags: %+v", d)
	}
	noDOM := Hex(0)
	p.SFPOptions = &noDOM
	if _, ok := p.Diagnostics(); ok {
		t.Error("diagnostics without DOM support")
	}
}

func TestSTPCounterDecode(t *testing.T) {
	c := STPCounterPort{C: "0000000a00000014000000010000000200fa"}
	v, ok := c.Decode()
	if !ok || v.BPDURx != 10 || v.BPDUTx != 20 || v.TCRx != 1 || v.TCTx != 2 || v.AgeTicks != 250 {
		t.Errorf("got %+v ok=%v", v, ok)
	}
}

func TestInformationParsing(t *testing.T) {
	i := Information{ChipTemp: "45.3 C", FlashSize: "2 MB"}
	if v, ok := i.ChipTempCelsius(); !ok || v != 45.3 {
		t.Errorf("temp %v %v", v, ok)
	}
	if v, ok := i.FlashSizeBytes(); !ok || v != 2<<20 {
		t.Errorf("flash %v %v", v, ok)
	}
	for in, want := range map[string]float64{"2.5G": 2.5e9, "1000M": 1e9, "100M": 1e8, "10M": 1e7, "10G": 1e10, "DOWN": 0} {
		if got := LinkSpeedBps(in); got != want {
			t.Errorf("LinkSpeedBps(%q) = %v", in, got)
		}
	}
}

func TestClientLoginAndRelogin(t *testing.T) {
	sw := fakeswitch.New("../../testdata", testPassword)
	defer sw.Close()
	c, err := NewClient(sw.URL, testPassword, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c.Lock()
	defer c.Unlock()

	info, err := c.Information(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Hostname != "RTLPlayground-89ab04" || info.Uptime == 0 {
		t.Errorf("unexpected info %+v", info)
	}
	if _, err := c.Ports(ctx); err != nil {
		t.Fatal(err)
	}
	if n := sw.Logins.Load(); n != 1 {
		t.Errorf("logins = %d, want 1 (session reuse)", n)
	}

	sw.ExpireSessions()
	if _, err := c.Traffic(ctx); err != nil {
		t.Fatalf("after session expiry: %v", err)
	}
	if n := sw.Logins.Load(); n != 2 {
		t.Errorf("logins = %d, want 2 (re-login)", n)
	}
}

func TestClientBadPassword(t *testing.T) {
	sw := fakeswitch.New("../../testdata", testPassword)
	defer sw.Close()
	c, _ := NewClient(sw.URL, "wrong", 5*time.Second)
	c.Lock()
	defer c.Unlock()
	if _, err := c.Information(context.Background()); !errors.Is(err, ErrAuth) {
		t.Fatalf("err = %v, want ErrAuth", err)
	}
}
