// Package hwproto implements real-world aerospace, UAV, and industrial hardware
// control wire protocols, part control API descriptors, and deterministic C99
// firmware driver generation so controller code authored in simulation runs on
// real physical hardware (STM32H7, PX4/ArduPilot, Linux SocketCAN, ARINC 429,
// MIL-STD-1553B, DroneCAN, DShot600, SAE J1939, CANopen CiA-402, 4-20 mA, PWM).
package hwproto

import "math"

// Protocol identifies a real-world physical/bus control interface.
type Protocol string

const (
	ProtocolARINC429        Protocol = "arinc429"
	ProtocolMIL1553B        Protocol = "mil_std_1553b"
	ProtocolMIL1760E        Protocol = "mil_std_1760e"
	ProtocolDroneCAN        Protocol = "dronecan"
	ProtocolDShot600        Protocol = "dshot600"
	ProtocolJ1939           Protocol = "sae_j1939"
	ProtocolCANopen402      Protocol = "canopen_cia402"
	ProtocolPWMServo        Protocol = "pwm_servo_us"
	ProtocolPWMPower        Protocol = "pwm_power_duty"
	ProtocolCurrentLoop420  Protocol = "current_4_20ma"
	ProtocolDiscrete28V     Protocol = "discrete_28v"
	ProtocolSPI             Protocol = "spi_burst"
	ProtocolUART            Protocol = "uart_ubx_nmea"
	ProtocolMAVLink         Protocol = "mavlink_v2"
	ProtocolEthernetUDP     Protocol = "ethernet_udp"
	ProtocolPassive         Protocol = "passive_mechanical"
)

// Direction specifies whether a control channel is an outgoing command or incoming telemetry.
type Direction string

const (
	DirCommand   Direction = "cmd"
	DirTelemetry Direction = "telem"
)

// ControlChannel describes a single real-world signal, bus frame, or register
// used to command or read back a physical component.
type ControlChannel struct {
	Name        string    `json:"name"`
	Direction   Direction `json:"direction"`
	Protocol    Protocol  `json:"protocol"`
	Address     string    `json:"address"` // Real address: e.g. "Label 133 (octal)", "DTID 1030", "PGN 61444 (0xF004)", "RT1/SA2", "0x607A"
	Units       string    `json:"units"`
	MinValue    float64   `json:"min_value"`
	MaxValue    float64   `json:"max_value"`
	RateHz      int       `json:"rate_hz"`
	FailSafeVal float64   `json:"failsafe_val"`
	Resolution  string    `json:"resolution,omitempty"` // e.g. "int14 [-8192..8191]", "BNR 18-bit", "0.125 rpm/bit", "11-bit + 4-bit CRC"
	Description string    `json:"description,omitempty"`
}

// HardwareControlAPI captures the complete real-life electrical, bus, protocol,
// failsafe, and channel specification for a physical aircraft/mechatronics part.
type HardwareControlAPI struct {
	PartID          string           `json:"part_id"`
	InstanceID      string           `json:"instance_id,omitempty"` // Optional placed item instance ID on an aircraft
	DisplayName     string           `json:"display_name"`
	Category        string           `json:"category"`
	PrimaryProtocol Protocol         `json:"primary_protocol"`
	BackupProtocol  Protocol         `json:"backup_protocol,omitempty"`
	BusRateKbps     int              `json:"bus_rate_kbps,omitempty"`
	VoltageNominalV float64          `json:"voltage_nominal_v,omitempty"`
	FailSafeMode    string           `json:"failsafe_mode"`
	ControllerRef   string           `json:"controller_ref"` // Real-world controller hardware/standard reference
	StandardRef     string           `json:"standard_ref,omitempty"`
	Channels        []ControlChannel `json:"channels"`
	Notes           string           `json:"notes,omitempty"`
}

// ActiveCommandChannels returns all outgoing command channels on this part.
func (a HardwareControlAPI) ActiveCommandChannels() []ControlChannel {
	out := make([]ControlChannel, 0, len(a.Channels))
	for _, ch := range a.Channels {
		if ch.Direction == DirCommand {
			out = append(out, ch)
		}
	}
	return out
}

// --- Real Wire-Level Protocol Encoders & Decoders ---

// ReverseBits8 reverses the 8 bits of an ARINC 429 octal label because ARINC 429
// transmits bits 8..1 MSB-first while data bits 9..32 are transmitted LSB-first.
func ReverseBits8(b uint8) uint8 {
	var r uint8
	for i := 0; i < 8; i++ {
		r = (r << 1) | ((b >> i) & 1)
	}
	return r
}

// ARINC429SSM defines standard 2-bit Sign/Status Matrix values for BNR words.
const (
	ARINC429SSMFailure   uint8 = 0x0 // 00 = Failure Warning
	ARINC429SSMNCD       uint8 = 0x1 // 01 = No Computed Data
	ARINC429SSMTest      uint8 = 0x2 // 10 = Functional Test
	ARINC429SSMNormal    uint8 = 0x3 // 11 = Normal Operation
)

// EncodeARINC429BNR encodes a real 32-bit ARINC 429 Binary (BNR) word with
// bit-reversed octal label (bits 1-8), 2-bit SDI (bits 9-10), 19-bit signed
// two's-complement data (bits 11-29 scaled to [-maxRange, +maxRange)), 2-bit SSM
// (bits 30-31), and strict odd parity (bit 32).
func EncodeARINC429BNR(labelOctal uint8, sdi uint8, val, maxRange float64, ssm uint8) uint32 {
	if maxRange <= 0 {
		maxRange = 1.0
	}
	clamped := math.Max(-maxRange, math.Min(maxRange*(1.0-1.0/262144.0), val))
	// 19-bit signed two's complement: sign bit at bit 29 (value bit 18), 18 magnitude bits.
	scaled := int32(math.Round((clamped / maxRange) * 262144.0))
	if scaled > 262143 {
		scaled = 262143
	}
	if scaled < -262144 {
		scaled = -262144
	}
	data19 := uint32(scaled) & 0x7FFFF

	var word uint32
	word |= uint32(ReverseBits8(labelOctal))
	word |= uint32(sdi&0x03) << 8
	word |= data19 << 10
	word |= uint32(ssm&0x03) << 29

	// Bit 32 (index 31): odd parity across all 32 bits.
	if popcount32(word)%2 == 0 {
		word |= 1 << 31
	}
	return word
}

// DecodeARINC429BNR decodes a 32-bit ARINC 429 BNR word and verifies odd parity.
func DecodeARINC429BNR(word uint32, maxRange float64) (labelOctal uint8, sdi uint8, val float64, ssm uint8, parityOK bool) {
	parityOK = (popcount32(word) % 2) == 1
	labelOctal = ReverseBits8(uint8(word & 0xFF))
	sdi = uint8((word >> 8) & 0x03)
	ssm = uint8((word >> 29) & 0x03)
	raw19 := int32((word >> 10) & 0x7FFFF)
	if raw19&(1<<18) != 0 {
		raw19 |= ^int32(0x7FFFF) // sign-extend 19-bit two's complement
	}
	val = (float64(raw19) / 262144.0) * maxRange
	return labelOctal, sdi, val, ssm, parityOK
}

// EncodeMIL1553Command encodes a standard 16-bit MIL-STD-1553B Command Word:
// bits 15..11 = RT address (0..31), bit 10 = T/R (1=Tx, 0=Rx),
// bits 9..5 = Subaddress (0..31), bits 4..0 = Word Count (1..32, where 32 encodes as 0).
func EncodeMIL1553Command(rtAddr uint8, transmit bool, subaddr uint8, wordCount uint8) uint16 {
	var w uint16
	w |= uint16(rtAddr&0x1F) << 11
	if transmit {
		w |= 1 << 10
	}
	w |= uint16(subaddr&0x1F) << 5
	wc := wordCount
	if wc >= 32 {
		wc = 0
	}
	w |= uint16(wc & 0x1F)
	return w
}

// DecodeMIL1553Command unpacks a 16-bit MIL-STD-1553B Command Word.
func DecodeMIL1553Command(w uint16) (rtAddr uint8, transmit bool, subaddr uint8, wordCount uint8) {
	rtAddr = uint8((w >> 11) & 0x1F)
	transmit = ((w >> 10) & 1) != 0
	subaddr = uint8((w >> 5) & 0x1F)
	wordCount = uint8(w & 0x1F)
	if wordCount == 0 && subaddr != 0 && subaddr != 31 {
		wordCount = 32
	}
	return rtAddr, transmit, subaddr, wordCount
}

// EncodeDShot encodes a real 16-bit DShot (DShot150/300/600/1200) ESC frame:
// bits 15..5 = 11-bit throttle (0 = disarm; 48..2047 = active throttle),
// bit 4 = telemetry request flag, bits 3..0 = 4-bit XOR nibble CRC
// (inverted when bidirectional == true per Betaflight/BLHeli_32 spec).
func EncodeDShot(throttleNorm float64, telemetry bool, bidirectional bool) uint16 {
	var raw uint16
	if throttleNorm > 0.0005 {
		t := math.Max(0, math.Min(1, throttleNorm))
		raw = 48 + uint16(math.Round(t*1999.0))
		if raw > 2047 {
			raw = 2047
		}
	}
	pkt := raw << 1
	if telemetry {
		pkt |= 1
	}
	crc := uint16((pkt ^ (pkt >> 4) ^ (pkt >> 8)) & 0x0F)
	if bidirectional {
		crc = (^crc) & 0x0F
	}
	return (pkt << 4) | crc
}

// DecodeDShot validates the 4-bit CRC and unpacks a 16-bit DShot frame.
func DecodeDShot(frame uint16, bidirectional bool) (throttleNorm float64, raw uint16, telemetry bool, crcOK bool) {
	pkt := frame >> 4
	gotCRC := frame & 0x0F
	wantCRC := (pkt ^ (pkt >> 4) ^ (pkt >> 8)) & 0x0F
	if bidirectional {
		wantCRC = (^wantCRC) & 0x0F
	}
	crcOK = gotCRC == wantCRC
	telemetry = (pkt & 1) != 0
	raw = (pkt >> 1) & 0x7FF
	if raw >= 48 {
		throttleNorm = float64(raw-48) / 1999.0
	}
	return throttleNorm, raw, telemetry, crcOK
}

// EncodeDroneCANID builds a real 29-bit DroneCAN / UAVCAN v0 broadcast CAN ID:
// bits 28..24 = priority (0..31), bits 23..8 = Data Type ID (e.g. 1030, 1010),
// bit 7 = 0 (message frame), bits 6..0 = Source Node ID (1..127).
func EncodeDroneCANID(priority uint8, dataTypeID uint16, sourceNodeID uint8) uint32 {
	var id uint32
	id |= uint32(priority&0x1F) << 24
	id |= uint32(dataTypeID) << 8
	id |= uint32(sourceNodeID & 0x7F)
	return id & 0x1FFFFFFF
}

// EncodeDroneCANESCRaw converts a normalized throttle [-1.0, +1.0] into the
// exact DroneCAN uavcan.equipment.esc.RawCommand (DTID 1030) int14 [-8192, +8191].
func EncodeDroneCANESCRaw(throttleNorm float64) int16 {
	clamped := math.Max(-1.0, math.Min(1.0, throttleNorm))
	v := int16(math.Round(clamped * 8191.0))
	if v > 8191 {
		v = 8191
	}
	if v < -8192 {
		v = -8192
	}
	return v
}

// Float32ToIEEE754Half converts float32 to IEEE-754 binary16 (used by DroneCAN
// uavcan.equipment.actuator.Command DTID 1010 and air_data messages).
func Float32ToIEEE754Half(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xFF) - 127 + 15
	mant := bits & 0x007FFFFF
	if exp <= 0 {
		if exp < -10 {
			return sign
		}
		mant |= 0x00800000
		shift := uint(14 - exp)
		return sign | uint16(mant>>shift)
	}
	if exp >= 31 {
		return sign | 0x7C00 // Inf
	}
	return sign | uint16(exp<<10) | uint16(mant>>13)
}

// EncodeJ1939CANID packs a real 29-bit SAE J1939 CAN identifier (priority, PGN, source address).
func EncodeJ1939CANID(priority uint8, pgn uint32, sourceAddr uint8) uint32 {
	return (uint32(priority&0x07) << 26) | ((pgn & 0x3FFFF) << 8) | uint32(sourceAddr)
}

// EncodeJ1939EEC1 packs SAE J1939 PGN 61444 (0xF004, Electronic Engine Controller 1)
// 8-byte payload used by Rotax 915 iS / heavy-fuel UAV ECUs:
// byte 2 = actual torque % (offset -125%, 1%/bit), bytes 3..4 (LE) = RPM at 0.125 rpm/bit.
func EncodeJ1939EEC1(rpm, torquePct float64) [8]byte {
	var b [8]byte
	b[0] = 0xF0 // Engine torque mode = not available / normal
	b[1] = 0xFF
	tp := int(math.Round(math.Max(-125, math.Min(125, torquePct)))) + 125
	b[2] = byte(tp)
	rpmRaw := uint16(math.Max(0, math.Min(65535, math.Round(rpm/0.125))))
	b[3] = byte(rpmRaw & 0xFF)
	b[4] = byte((rpmRaw >> 8) & 0xFF)
	b[5] = 0x00 // Source address of controlling device
	b[6] = 0xFF
	b[7] = 0xFF
	return b
}

// DecodeJ1939EEC1 unpacks RPM and torque % from a PGN 61444 EEC1 8-byte CAN frame.
func DecodeJ1939EEC1(b [8]byte) (rpm, torquePct float64) {
	torquePct = float64(int(b[2]) - 125)
	raw := uint16(b[3]) | (uint16(b[4]) << 8)
	rpm = float64(raw) * 0.125
	return rpm, torquePct
}

// EncodePWMServoUS maps normalized deflection [-1.0, +1.0] to standard 1000..2000 us PWM.
func EncodePWMServoUS(norm float64) uint16 {
	clamped := math.Max(-1.0, math.Min(1.0, norm))
	return uint16(math.Round(1500.0 + clamped*500.0))
}

// EncodeCurrentLoop420mA maps normalized [0.0, 1.0] to 4.0..20.0 mA industrial current loop.
func EncodeCurrentLoop420mA(norm float64) float64 {
	clamped := math.Max(0.0, math.Min(1.0, norm))
	return 4.0 + clamped*16.0
}

// DecodeCurrentLoop420mA converts measured milliamps back to [0.0, 1.0] with real
// NAMUR NE43 open-wire (<3.6 mA) and short-circuit (>21.0 mA) fault detection.
func DecodeCurrentLoop420mA(mA float64) (norm float64, fault string) {
	if mA < 3.6 {
		return 0, "open_circuit_under_3.6mA"
	}
	if mA > 21.0 {
		return 1, "short_circuit_over_21mA"
	}
	return math.Max(0, math.Min(1, (mA-4.0)/16.0)), ""
}

// SolenoidPeakHoldDuty computes realistic 28V solenoid MOSFET PWM duty cycle:
// 100% pull-in for the first 50 ms after energize, then 35% hold to cut coil heat by ~88%.
func SolenoidPeakHoldDuty(enable bool, energizedMs float64) float64 {
	if !enable {
		return 0.0
	}
	if energizedMs < 50.0 {
		return 1.0
	}
	return 0.35
}

func popcount32(x uint32) int {
	c := 0
	for x != 0 {
		x &= x - 1
		c++
	}
	return c
}
