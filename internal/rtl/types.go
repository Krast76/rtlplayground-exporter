package rtl

import (
	"strconv"
	"strings"
)

// Information is returned by /information.json.
type Information struct {
	IPAddress      string `json:"ip_address"`
	IPGateway      string `json:"ip_gateway"`
	IPNetmask      string `json:"ip_netmask"`
	SyslogServer   string `json:"syslog_server"`
	SessionTimeout int64  `json:"session_timeout"`
	IPSource       string `json:"ip_source"`
	MACAddress     string `json:"mac_address"`
	Hostname       string `json:"hostname"`
	SWVersion      string `json:"sw_ver"`
	BuildDate      string `json:"build_date"`
	Uptime         Hex    `json:"uptime"`
	HWVersion      string `json:"hw_ver"`
	PCBVersion     string `json:"pcb_ver"`
	ChipTemp       string `json:"chip_temp"`
	FlashSize      string `json:"flash_size"`
}

// ChipTempCelsius parses ChipTemp ("45.3 C").
func (i Information) ChipTempCelsius() (float64, bool) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(i.ChipTemp), "C"))
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

// FlashSizeBytes parses FlashSize ("2 MB").
func (i Information) FlashSizeBytes() (float64, bool) {
	f := strings.Fields(i.FlashSize)
	if len(f) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, false
	}
	mult := 1.0
	if len(f) > 1 {
		switch strings.ToUpper(f[1]) {
		case "KB", "K", "KIB":
			mult = 1 << 10
		case "MB", "M", "MIB":
			mult = 1 << 20
		case "GB", "G", "GIB":
			mult = 1 << 30
		}
	}
	return v * mult, true
}

// Port is an entry of /ports.json. SFP ports carry optional module data.
type Port struct {
	Port       int      `json:"port"`
	Name       string   `json:"name"`
	IsSFP      bool     `json:"isSFP"`
	Enabled    bool     `json:"enabled"`
	Advertised []string `json:"adv"`
	MTU        Hex      `json:"mtu"`

	SFPVendor     string `json:"sfp_vendor"`
	SFPModel      string `json:"sfp_model"`
	SFPSerial     string `json:"sfp_serial"`
	SFPOptions    *Hex   `json:"sfp_options"`
	SFPState      *Hex   `json:"sfp_state"`
	SFPLOS        *Hex   `json:"sfp_los"`
	SFPTemp       string `json:"sfp_temp"`
	SFPTempCal    string `json:"sfp_temp_cal"`
	SFPVcc        string `json:"sfp_vcc"`
	SFPVccCal     string `json:"sfp_vcc_cal"`
	SFPTxBias     string `json:"sfp_txbias"`
	SFPTxBiasCal  string `json:"sfp_txbias_cal"`
	SFPTxPower    string `json:"sfp_txpower"`
	SFPTxPowerCal string `json:"sfp_txpower_cal"`
	SFPRxPower    string `json:"sfp_rxpower"`
	SFPRxPowerCal string `json:"sfp_rxpower_cal"`
}

// SFPDiag holds decoded SFF-8472 digital diagnostics.
type SFPDiag struct {
	TemperatureC float64
	VccVolts     float64
	TxBiasAmps   float64
	TxPowerWatts float64
	RxPowerWatts float64
	TxFault      bool
	TxDisabled   bool
	RxLOS        bool
}

// HasDiagnostics reports whether the module implements digital diagnostics
// (SFF-8472 options bit 0x40), as the web UI does.
func (p Port) HasDiagnostics() bool {
	return p.IsSFP && p.SFPOptions != nil && *p.SFPOptions&0x40 != 0
}

// Diagnostics decodes the module DOM values exactly like the web UI.
func (p Port) Diagnostics() (SFPDiag, bool) {
	if !p.HasDiagnostics() {
		return SFPDiag{}, false
	}
	var state uint64
	if p.SFPState != nil {
		state = uint64(*p.SFPState)
	}
	return SFPDiag{
		TemperatureC: calSlopeOffset(i16(p.SFPTemp), p.SFPTempCal) / 256,
		VccVolts:     calSlopeOffset(u16(p.SFPVcc), p.SFPVccCal) / 10000,
		TxBiasAmps:   calSlopeOffset(u16(p.SFPTxBias), p.SFPTxBiasCal) / 500 / 1000, // UI shows mA
		TxPowerWatts: calSlopeOffset(u16(p.SFPTxPower), p.SFPTxPowerCal) / 10000 / 1000,
		RxPowerWatts: calRxPower(u16(p.SFPRxPower), p.SFPRxPowerCal) / 10000 / 1000,
		TxFault:      state&0x4 != 0,
		TxDisabled:   state&0x80 != 0,
		RxLOS:        state&0x2 != 0,
	}, true
}

// RxLOSPin returns the loss-of-signal pin state, if reported.
func (p Port) RxLOSPin() (bool, bool) {
	if p.SFPLOS == nil {
		return false, false
	}
	return *p.SFPLOS != 0, true
}

// Traffic is an entry of /traffic.json.
type Traffic struct {
	Port   int    `json:"port"`
	Link   string `json:"link"`
	TxGood Hex    `json:"txG"`
	TxBad  Hex    `json:"txB"`
	RxGood Hex    `json:"rxG"`
	RxBad  Hex    `json:"rxB"`
	MACs   Hex    `json:"macs"`
}

// LearnedMACs mirrors the web UI (macs & 0x1fff).
func (t Traffic) LearnedMACs() uint64 { return uint64(t.MACs) & 0x1fff }

// LinkSpeedBps converts the link string to bits per second. 0 means down.
func LinkSpeedBps(link string) float64 {
	switch strings.ToUpper(strings.TrimSpace(link)) {
	case "10M":
		return 10e6
	case "100M":
		return 100e6
	case "500M":
		return 500e6
	case "1000M", "1G":
		return 1e9
	case "2.5G", "2500M":
		return 2.5e9
	case "5G", "5000M":
		return 5e9
	case "10G", "10000M":
		return 10e9
	}
	return 0
}

// Bandwidth is an entry of /bandwidth.json. Rates are in units of 16 kbit/s.
type Bandwidth struct {
	Port           int    `json:"port"`
	IngressLimited bool   `json:"iLimited"`
	IngressBW      Hex    `json:"iBW"`
	IngressAction  string `json:"iAction"`
	EgressLimited  bool   `json:"eLimited"`
	EgressBW       Hex    `json:"eBW"`
}

// BandwidthUnlimited is the raw value the firmware reports for "no limit".
const BandwidthUnlimited = 0x0fffff

// BandwidthBps converts a raw rate limit value to bits per second.
func BandwidthBps(raw Hex) float64 { return float64(raw) * 16 * 1000 }

// STP is /stp.json.
type STP struct {
	On           bool      `json:"on"`
	Type         string    `json:"type"`
	Prio         int       `json:"prio"`
	Hello        int       `json:"hello"`
	MaxAge       int       `json:"maxage"`
	Fwd          int       `json:"fwd"`
	TxHold       int       `json:"txhold"`
	PathCostStd  string    `json:"pcs"`
	BPDUHandling string    `json:"bh"`
	TCSeconds    Hex       `json:"tcs"`
	RootMaxAge   int       `json:"rMaxage"`
	RootFwd      int       `json:"rFwd"`
	RootPrio     Hex       `json:"rootPrio"`
	RootMAC      string    `json:"rootMac"`
	MyMAC        string    `json:"myMac"`
	Cost         Hex       `json:"cost"`
	WeRoot       bool      `json:"weRoot"`
	TC           Hex       `json:"tc"`
	Ports        []STPPort `json:"ports"`
}

// STP port flag bits (STP_PF in the web UI).
const (
	STPFlagEnabled   = 1
	STPFlagAdminEdge = 2
	STPFlagAutoEdge  = 4
	STPFlagBPDUGuard = 8
	STPFlagRootGuard = 16
	STPFlagFilter    = 32
	STPFlagOperEdge  = 64
	STPFlagTripped   = 128
)

// STPPort is a port (or LAG) entry of /stp.json.
type STPPort struct {
	Port             int    `json:"p"`
	LAG              int    `json:"lag"`
	Members          []int  `json:"mbr"`
	State            int    `json:"st"`
	Role             int    `json:"role"`
	Flags            int    `json:"f"`
	PathCost         Hex    `json:"pc"`
	Prio             int    `json:"prio"`
	P2P              int    `json:"p2"`
	Link             int    `json:"lk"`
	Legacy           int    `json:"lg"`
	DesignatedBridge string `json:"db"`
	DesignatedPort   string `json:"dp"`
	DesignatedCost   Hex    `json:"dc"`
}

// STPCounters is /stpcnt.json.
type STPCounters struct {
	On    bool             `json:"on"`
	Hz    int              `json:"hz"`
	TC    Hex              `json:"tc"`
	Ports []STPCounterPort `json:"ports"`
}

// STPCounterPort is one entry of /stpcnt.json. C packs four 32-bit counters
// followed by a 16-bit age in ticks, all as fixed-width hex.
type STPCounterPort struct {
	Port int    `json:"p"`
	LAG  int    `json:"lag"`
	C    string `json:"c"`
}

// Decoded STP per-port counters.
type STPPortCounters struct {
	BPDURx, BPDUTx, TCRx, TCTx uint64
	AgeTicks                   uint64
	AgeSaturated               bool
}

// Decode splits the packed counter string.
func (s STPCounterPort) Decode() (STPPortCounters, bool) {
	if len(s.C) < 36 {
		return STPPortCounters{}, false
	}
	var v [4]uint64
	for i := range v {
		n, err := ParseHex(s.C[8*i : 8*i+8])
		if err != nil {
			return STPPortCounters{}, false
		}
		v[i] = n
	}
	age, err := ParseHex(s.C[32:36])
	if err != nil {
		return STPPortCounters{}, false
	}
	return STPPortCounters{BPDURx: v[0], BPDUTx: v[1], TCRx: v[2], TCTx: v[3], AgeTicks: age, AgeSaturated: age == 0xffff}, true
}

// StormRule is a single storm-control rule.
type StormRule struct {
	Enabled bool   `json:"enabled"`
	Unit    string `json:"unit"`
	Rate    Hex    `json:"rate"`
}

// Storm is an entry of /storm.json.
type Storm struct {
	Port   int       `json:"port"`
	Bcast  StormRule `json:"bcast"`
	Mcast  StormRule `json:"mcast"`
	Ucast  StormRule `json:"ucast"`
	UMcast StormRule `json:"umcast"`
}

// Mirror is /mirror.json.
type Mirror struct {
	Enabled    bool  `json:"enabled"`
	MirrorPort int   `json:"mirrorPort"`
	MirrorRx   []int `json:"mirror_rx"`
	MirrorTx   []int `json:"mirror_tx"`
}

// LLDP is /lldp.json.
type LLDP struct {
	On         bool `json:"on"`
	PortStatus []struct {
		Port      int    `json:"port"`
		Name      string `json:"name"`
		Permitted bool   `json:"permitted"`
	} `json:"portStatus"`
}

// LAGs is /lag.json.
type LAGs struct {
	LAGs []struct {
		Num     int    `json:"lagNum"`
		Type    string `json:"type"`
		Members []int  `json:"members"`
		Hash    string `json:"hash"`
	} `json:"lags"`
	Ports []struct {
		Port         int    `json:"p"`
		LAG          int    `json:"lag"` // 255 = none
		ActorState   Hex    `json:"a"`
		PartnerState Hex    `json:"pt"`
		RxState      int    `json:"rs"`
		RxLACPDUs    Hex    `json:"rx"`
		PartnerSys   string `json:"psys"`
	} `json:"ports"`
}

// Isolation is an entry of /isolation.json.
type Isolation struct {
	Port  int   `json:"port"`
	Allow []int `json:"allow"`
}

// EEE is an entry of /eee.json.
type EEE struct {
	Port        int      `json:"port"`
	IsSFP       bool     `json:"isSFP"`
	Advertised  []string `json:"advertised"`
	LinkPartner []string `json:"linkPartner"`
	Active      *bool    `json:"active"`
}

// VLANList is /vlanlist.json.
type VLANList struct {
	Mgmt int `json:"mgmt"`
	VLAN []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"vlan"`
}

// VLAN is /vlan.json?vid=N.
type VLAN struct {
	Untagged []int  `json:"untagged_members"`
	Tagged   []int  `json:"tagged_members"`
	Name     string `json:"name"`
	PVID     []int  `json:"pvid"`
}
