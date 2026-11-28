package rtl

import (
	"strings"
	"unicode"
)

type mibWord struct {
	High string // name of the full 64-bit counter (size 8) or of the high 32 bits
	Size int    // 8 = single 64-bit counter, 4 = two 32-bit counters
	Low  string // name of the low 32 bits (size 4 only)
}

// Counter is one decoded MIB counter.
type Counter struct {
	Name  string // human-readable name from the firmware UI
	Key   string // snake_case identifier derived from Name
	Value uint64
	Index int // word index in the counters.json array
}

// DecodeCounters converts the raw words of /counters.json into named counters,
// following decodeCounters() in the firmware web UI. Words beyond the known
// layout are ignored: firmware v0.1.0 appends the first three words of the
// next port's block (in/out octets, in unicast), so they are duplicates.
func DecodeCounters(words []Hex) []Counter {
	out := make([]Counter, 0, len(words)*2)
	for i, w := range words {
		v := uint64(w)
		if i >= len(mibLayout) {
			break
		}
		m := mibLayout[i]
		if m.Size == 8 {
			if m.High != "" {
				out = append(out, Counter{Name: m.High, Key: CounterKey(m.High), Value: v, Index: i})
			}
			continue
		}
		if m.High != "" {
			out = append(out, Counter{Name: m.High, Key: CounterKey(m.High), Value: v >> 32, Index: i})
		}
		if m.Low != "" {
			out = append(out, Counter{Name: m.Low, Key: CounterKey(m.Low), Value: v & 0xffffffff, Index: i})
		}
	}
	return out
}

// CounterKey turns a MIB counter name into a snake_case identifier usable in a
// Prometheus metric name, e.g. "TX Ether Pkts >1518 Octets" ->
// "tx_ether_pkts_over_1518_octets".
func CounterKey(name string) string {
	name = strings.ReplaceAll(name, ">", " over ")
	var b strings.Builder
	lastUnderscore := true
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastUnderscore = false
			continue
		}
		if !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}
