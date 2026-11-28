package rtl

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Hex is an unsigned integer that the firmware encodes as a hexadecimal
// string, with or without a "0x" prefix ("0x2a2", "8000"). Plain JSON numbers
// are accepted too.
type Hex uint64

// UnmarshalJSON implements json.Unmarshaler.
func (h *Hex) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	if len(b) > 0 && b[0] != '"' {
		var n uint64
		if err := json.Unmarshal(b, &n); err != nil {
			return fmt.Errorf("hex: %w", err)
		}
		*h = Hex(n)
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := ParseHex(s)
	if err != nil {
		return err
	}
	*h = Hex(v)
	return nil
}

// ParseHex parses a hexadecimal string with an optional 0x prefix. An empty
// string parses as zero.
func ParseHex(s string) (uint64, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		return 0, fmt.Errorf("parse hex %q: %w", s, err)
	}
	return v, nil
}

// u16 mirrors pU16 from the web UI.
func u16(s string) float64 {
	v, _ := ParseHex(s)
	return float64(v & 0xffff)
}

// i16 mirrors pI16 from the web UI (sign-magnitude style decoding of a 16-bit
// two's complement value).
func i16(s string) float64 {
	v, _ := ParseHex(s)
	n := int64(v & 0x7fff)
	if v&0x8000 != 0 {
		return float64(n - 0x8000)
	}
	return float64(n)
}

// calSlopeOffset mirrors calSO: applies SFF-8472 external calibration
// (16-bit unsigned slope in 1/256 units followed by a signed 16-bit offset).
func calSlopeOffset(val float64, cal string) float64 {
	cal = strings.TrimPrefix(cal, "0x")
	if len(cal) != 8 {
		return val
	}
	return u16(cal[0:4])/256*val + i16(cal[4:8])
}

// calRxPower mirrors calRx: SFF-8472 external calibration of received power
// using a 4th-order polynomial with big-endian IEEE754 float32 coefficients
// (Rx_PWR(4) .. Rx_PWR(0)).
func calRxPower(val float64, cal string) float64 {
	cal = strings.TrimPrefix(cal, "0x")
	if len(cal) != 40 {
		return val
	}
	var c [5]float64
	for i := range c {
		bits, err := strconv.ParseUint(cal[i*8:i*8+8], 16, 32)
		if err != nil {
			return val
		}
		c[i] = float64(math.Float32frombits(uint32(bits)))
	}
	return (((c[0]*val+c[1])*val+c[2])*val+c[3])*val + c[4] // Horner form
}
