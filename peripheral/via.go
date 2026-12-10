package peripheral

import "fmt"

// VIA emulates the 6522 Versatile Interface Adapter — the canonical 6502 I/O
// chip (Apple II cards, VIC-20, BBC Micro, the Ben Eater 6502 kit). It claims
// sixteen registers from Base:
//
//	$0 ORB/IRB   $4 T1C-L   $8 T2C-L   $C PCR
//	$1 ORA/IRA   $5 T1C-H   $9 T2C-H   $D IFR
//	$2 DDRB      $6 T1L-L   $A SR      $E IER
//	$3 DDRA      $7 T1L-H   $B ACR     $F ORA (no handshake)
//
// Time advances through Tick (cpu.Ticker): MMIO fans each instruction's cycle
// delta out, and the VIA runs that many Φ2 cycles. Timers therefore resolve at
// instruction granularity for register reads, but count exact cycles.
//
// Modeled: both ports with DDR masking and host-driven input pins; Timer 1
// one-shot / free-run with PB7 output; Timer 2 one-shot / PB6 pulse counting;
// the shift register in all eight ACR modes (Φ2, T2 and CB1 clocks; CB2 data);
// CA1/CB1 edge interrupts; CA2/CB2 input, handshake, pulse and manual-output
// modes; IFR/IER driving the CPU IRQ line through IRQSink.
//
// Not modeled: ACR input latching (bits 0-1 — port reads always return live
// pins), and the Φ2/T2 shift clock rates are the datasheet's nominal rates
// (Φ2: one bit per 2 cycles; T2: one bit per 2·(T2L-L+2) cycles), not
// validated against silicon.
type VIA struct {
	Base uint16

	irq    IRQSink
	irqSrc string

	orb, ora     byte
	ddrb, ddra   byte
	pinsB, pinsA byte // host-driven input levels

	t1c, t1l uint16
	t1Armed  bool // one-shot: IRQ not yet delivered since the last T1C-H write
	t1Reload bool // free-run: reload from the latch on the next cycle
	pb7      bool // PB7 timer output level (ACR bit 7)

	t2c     uint16
	t2ll    byte // T2 low-order latch
	t2Armed bool

	sr      byte
	srCount int // bits left in the current transfer; 0 = idle
	srPhase int // cycles until the next shift clock

	acr, pcr byte
	ifr, ier byte // IFR bits 0-6 (bit 7 computed), IER bits 0-6

	ca1, cb1       bool // last input levels, for edge detection
	ca2In, cb2In   bool
	ca2Out, cb2Out bool
	ca2Pulse       bool // CA2 pulse-output mode: return high next cycle
	cb2Pulse       bool
}

// 6522 IFR/IER bit positions.
const (
	viaIntCA2 = 1 << 0
	viaIntCA1 = 1 << 1
	viaIntSR  = 1 << 2
	viaIntCB2 = 1 << 3
	viaIntCB1 = 1 << 4
	viaIntT2  = 1 << 5
	viaIntT1  = 1 << 6
	viaIntAny = 1 << 7
)

// NewVIA creates a 6522 at Base. The power-on state has all registers clear
// (ports input, timers idle, interrupts disabled), CA2/CB2 idle high.
func NewVIA(base uint16) *VIA {
	return &VIA{
		Base:   base,
		irqSrc: fmt.Sprintf("via@$%04X", base),
		ca2Out: true, cb2Out: true,
		ca2In: true, cb2In: true,
		ca1: true, cb1: true,
	}
}

// SetIRQ wires the CPU interrupt line. Pass the *cpu.CPU; nil disables.
func (v *VIA) SetIRQ(irq IRQSink) { v.irq = irq }

func (v *VIA) Range() (uint16, uint16) { return v.Base, v.Base + 15 }

func (v *VIA) setFlag(bits byte)   { v.ifr |= bits; v.updateIRQ() }
func (v *VIA) clearFlag(bits byte) { v.ifr &^= bits; v.updateIRQ() }

func (v *VIA) irqActive() bool { return v.ifr&v.ier&0x7F != 0 }

func (v *VIA) updateIRQ() {
	if v.irq == nil {
		return
	}
	if v.irqActive() {
		v.irq.AssertIRQSource(v.irqSrc)
	} else {
		v.irq.ClearIRQSource(v.irqSrc)
	}
}

func (v *VIA) ifrValue() byte {
	f := v.ifr & 0x7F
	if v.irqActive() {
		f |= viaIntAny
	}
	return f
}

func (v *VIA) t1FreeRun() bool  { return v.acr&0x40 != 0 }
func (v *VIA) t1PB7() bool      { return v.acr&0x80 != 0 }
func (v *VIA) t2Pulse() bool    { return v.acr&0x20 != 0 }
func (v *VIA) srMode() byte     { return (v.acr >> 2) & 7 }
func (v *VIA) ca2Mode() byte    { return (v.pcr >> 1) & 7 }
func (v *VIA) cb2Mode() byte    { return (v.pcr >> 5) & 7 }
func (v *VIA) ca1Rising() bool  { return v.pcr&0x01 != 0 }
func (v *VIA) cb1Rising() bool  { return v.pcr&0x10 != 0 }
func indepMode(mode byte) bool  { return mode == 1 || mode == 3 }
func risingMode(mode byte) bool { return mode == 2 || mode == 3 }

// PortA returns the levels on the PA pins: output bits from ORA, input bits
// from the host-driven pins.
func (v *VIA) PortA() byte { return v.ora&v.ddra | v.pinsA&^v.ddra }

// PortB returns the levels on the PB pins; PB7 follows the Timer 1 output
// when ACR bit 7 is set.
func (v *VIA) PortB() byte {
	b := v.orb&v.ddrb | v.pinsB&^v.ddrb
	if v.t1PB7() {
		b &^= 0x80
		if v.pb7 {
			b |= 0x80
		}
	}
	return b
}

// CA2 / CB2 report the control lines' output level (meaningful in the
// output modes and, for CB2, while the shift register drives it).
func (v *VIA) CA2() bool { return v.ca2Out }
func (v *VIA) CB2() bool { return v.cb2Out }

// SetPortAInput drives the PA input pins.
func (v *VIA) SetPortAInput(b byte) { v.pinsA = b }

// SetPortBInput drives the PB input pins. A falling edge on PB6 counts Timer 2
// down in pulse-counting mode.
func (v *VIA) SetPortBInput(b byte) {
	fell := v.pinsB&0x40 != 0 && b&0x40 == 0
	v.pinsB = b
	if fell && v.t2Pulse() && v.ddrb&0x40 == 0 {
		v.t2c--
		if v.t2c == 0 && v.t2Armed {
			v.t2Armed = false
			v.setFlag(viaIntT2)
		}
	}
}

// SetCA1 drives the CA1 input; the PCR-selected edge sets IFR CA1 and, in
// handshake mode, raises CA2.
func (v *VIA) SetCA1(level bool) {
	if level == v.ca1 {
		return
	}
	v.ca1 = level
	if level == v.ca1Rising() {
		v.setFlag(viaIntCA1)
		if v.ca2Mode() == 4 {
			v.ca2Out = true
		}
	}
}

// SetCB1 drives the CB1 input. Its PCR-selected edge sets IFR CB1; a rising
// edge also clocks the shift register in the external-clock modes.
func (v *VIA) SetCB1(level bool) {
	if level == v.cb1 {
		return
	}
	v.cb1 = level
	if level == v.cb1Rising() {
		v.setFlag(viaIntCB1)
		if v.cb2Mode() == 4 {
			v.cb2Out = true
		}
	}
	if level && (v.srMode() == 3 || v.srMode() == 7) && v.srCount > 0 {
		v.shiftBit()
	}
}

// SetCA2 / SetCB2 drive the control lines in their input modes.
func (v *VIA) SetCA2(level bool) {
	if level == v.ca2In {
		return
	}
	v.ca2In = level
	if m := v.ca2Mode(); m < 4 && level == risingMode(m) {
		v.setFlag(viaIntCA2)
	}
}

func (v *VIA) SetCB2(level bool) {
	if level == v.cb2In {
		return
	}
	v.cb2In = level
	if m := v.cb2Mode(); m < 4 && level == risingMode(m) {
		v.setFlag(viaIntCB2)
	}
}

// portAAccess applies the ORA ($1) read/write side effects: clear CA1 (and
// CA2 unless independent), and drive the CA2 handshake/pulse output low.
func (v *VIA) portAAccess() {
	clr := byte(viaIntCA1)
	if !indepMode(v.ca2Mode()) {
		clr |= viaIntCA2
	}
	v.clearFlag(clr)
	switch v.ca2Mode() {
	case 4:
		v.ca2Out = false
	case 5:
		v.ca2Out, v.ca2Pulse = false, true
	}
}

// portBAccess is portAAccess for ORB. The CB2 handshake fires on writes only.
func (v *VIA) portBAccess(write bool) {
	clr := byte(viaIntCB1)
	if !indepMode(v.cb2Mode()) {
		clr |= viaIntCB2
	}
	v.clearFlag(clr)
	if !write {
		return
	}
	switch v.cb2Mode() {
	case 4:
		v.cb2Out = false
	case 5:
		v.cb2Out, v.cb2Pulse = false, true
	}
}

func (v *VIA) Read(addr uint16) byte {
	switch addr - v.Base {
	case 0x0:
		v.portBAccess(false)
		return v.PortB()
	case 0x1:
		v.portAAccess()
		return v.PortA()
	case 0x4:
		v.clearFlag(viaIntT1)
		return byte(v.t1c)
	case 0x8:
		v.clearFlag(viaIntT2)
		return byte(v.t2c)
	case 0xA:
		v.srAccess()
		return v.sr
	}
	return v.Peek(addr)
}

// Peek is the side-effect-free debug read (peripheral.Peeker).
func (v *VIA) Peek(addr uint16) byte {
	switch addr - v.Base {
	case 0x0:
		return v.PortB()
	case 0x1, 0xF:
		return v.PortA()
	case 0x2:
		return v.ddrb
	case 0x3:
		return v.ddra
	case 0x4:
		return byte(v.t1c)
	case 0x5:
		return byte(v.t1c >> 8)
	case 0x6:
		return byte(v.t1l)
	case 0x7:
		return byte(v.t1l >> 8)
	case 0x8:
		return byte(v.t2c)
	case 0x9:
		return byte(v.t2c >> 8)
	case 0xA:
		return v.sr
	case 0xB:
		return v.acr
	case 0xC:
		return v.pcr
	case 0xD:
		return v.ifrValue()
	case 0xE:
		return v.ier | 0x80
	}
	return 0
}

func (v *VIA) Write(addr uint16, b byte) {
	switch addr - v.Base {
	case 0x0:
		v.orb = b
		v.portBAccess(true)
	case 0x1:
		v.ora = b
		v.portAAccess()
	case 0x2:
		v.ddrb = b
	case 0x3:
		v.ddra = b
	case 0x4, 0x6:
		v.t1l = v.t1l&0xFF00 | uint16(b)
	case 0x5: // load latch high, transfer latch to counter, start
		v.t1l = v.t1l&0x00FF | uint16(b)<<8
		v.t1c = v.t1l
		v.t1Armed, v.t1Reload = true, false
		v.clearFlag(viaIntT1)
		if v.t1PB7() {
			v.pb7 = false
		}
	case 0x7:
		v.t1l = v.t1l&0x00FF | uint16(b)<<8
		v.clearFlag(viaIntT1)
	case 0x8:
		v.t2ll = b
	case 0x9:
		v.t2c = uint16(b)<<8 | uint16(v.t2ll)
		v.t2Armed = true
		v.clearFlag(viaIntT2)
	case 0xA:
		v.sr = b
		v.srAccess()
	case 0xB:
		v.acr = b
		if v.srMode() == 0 {
			v.srCount = 0
		}
	case 0xC:
		v.pcr = b
		switch v.ca2Mode() {
		case 6:
			v.ca2Out = false
		case 7, 4, 5:
			v.ca2Out = true
		}
		switch v.cb2Mode() {
		case 6:
			v.cb2Out = false
		case 7, 4, 5:
			v.cb2Out = true
		}
	case 0xD:
		v.clearFlag(b & 0x7F)
	case 0xE:
		if b&0x80 != 0 {
			v.ier |= b & 0x7F
		} else {
			v.ier &^= b & 0x7F
		}
		v.updateIRQ()
	case 0xF:
		v.ora = b
	}
}

// srAccess starts an 8-bit transfer on an SR read or write and clears IFR SR.
func (v *VIA) srAccess() {
	v.clearFlag(viaIntSR)
	if v.srMode() == 0 {
		return
	}
	v.srCount = 8
	v.srPhase = v.srPeriod()
}

// srPeriod is the cycles per shift clock for the internally-clocked modes.
func (v *VIA) srPeriod() int {
	switch v.srMode() {
	case 2, 6: // Φ2
		return 2
	case 1, 4, 5: // T2 low-order latch
		return 2 * (int(v.t2ll) + 2)
	}
	return 0 // external CB1 clock
}

// shiftBit moves one bit: shift-in modes (1-3) sample CB2 into bit 0;
// shift-out modes (4-7) rotate bit 7 out onto CB2 and back into bit 0.
func (v *VIA) shiftBit() {
	mode := v.srMode()
	if mode < 4 {
		in := byte(0)
		if v.cb2In {
			in = 1
		}
		v.sr = v.sr<<1 | in
	} else {
		out := v.sr >> 7
		v.cb2Out = out != 0
		v.sr = v.sr<<1 | out
	}
	if mode == 4 { // free-running shift out: recirculates, never interrupts
		return
	}
	v.srCount--
	if v.srCount == 0 {
		v.setFlag(viaIntSR)
	}
}

// Tick advances the VIA by cycles Φ2 cycles (cpu.Ticker).
func (v *VIA) Tick(cycles int) {
	for range cycles {
		v.cycle()
	}
}

func (v *VIA) cycle() {
	if v.ca2Pulse {
		v.ca2Out, v.ca2Pulse = true, false
	}
	if v.cb2Pulse {
		v.cb2Out, v.cb2Pulse = true, false
	}

	// Timer 1: counts N..0, $FFFF; the pass through zero is the timeout.
	// Free-run reloads the latch on the following cycle (period N+2).
	if v.t1Reload {
		v.t1c, v.t1Reload = v.t1l, false
	} else {
		v.t1c--
		if v.t1c == 0xFFFF {
			if v.t1FreeRun() {
				v.t1Reload = true
				v.setFlag(viaIntT1)
				v.pb7 = !v.pb7
			} else if v.t1Armed {
				v.t1Armed = false
				v.setFlag(viaIntT1)
				v.pb7 = true
			}
		}
	}

	// Timer 2 (timed mode): one-shot; keeps decrementing after timeout.
	if !v.t2Pulse() {
		v.t2c--
		if v.t2c == 0xFFFF && v.t2Armed {
			v.t2Armed = false
			v.setFlag(viaIntT2)
		}
	}

	if v.srCount > 0 {
		if p := v.srPeriod(); p > 0 {
			v.srPhase--
			if v.srPhase <= 0 {
				v.srPhase = p
				v.shiftBit()
			}
		}
	}
}

// viaSnapshotLen is the fixed Snapshot size.
const viaSnapshotLen = 23

// Snapshot packs the VIA's state for the reverse-step ring (Snapshotable).
func (v *VIA) Snapshot() []byte {
	bools := []bool{v.t1Armed, v.t1Reload, v.pb7, v.t2Armed, v.ca1, v.cb1,
		v.ca2In, v.cb2In, v.ca2Out, v.cb2Out, v.ca2Pulse, v.cb2Pulse}
	var flags uint16
	for i, b := range bools {
		if b {
			flags |= 1 << i
		}
	}
	return []byte{
		v.orb, v.ora, v.ddrb, v.ddra, v.pinsB, v.pinsA,
		byte(v.t1c), byte(v.t1c >> 8), byte(v.t1l), byte(v.t1l >> 8),
		byte(v.t2c), byte(v.t2c >> 8), v.t2ll,
		v.sr, byte(v.srCount), byte(v.srPhase), byte(v.srPhase >> 8),
		v.acr, v.pcr, v.ifr, v.ier,
		byte(flags), byte(flags >> 8),
	}
}

// Restore unpacks Snapshot's form. Out-of-shape input resets to power-on.
func (v *VIA) Restore(s []byte) {
	if len(s) != viaSnapshotLen {
		irq := v.irq
		*v = *NewVIA(v.Base)
		v.irq = irq
		v.updateIRQ()
		return
	}
	v.orb, v.ora, v.ddrb, v.ddra, v.pinsB, v.pinsA = s[0], s[1], s[2], s[3], s[4], s[5]
	v.t1c = uint16(s[6]) | uint16(s[7])<<8
	v.t1l = uint16(s[8]) | uint16(s[9])<<8
	v.t2c = uint16(s[10]) | uint16(s[11])<<8
	v.t2ll = s[12]
	v.sr, v.srCount = s[13], int(s[14])
	v.srPhase = int(s[15]) | int(s[16])<<8
	v.acr, v.pcr, v.ifr, v.ier = s[17], s[18], s[19], s[20]
	flags := uint16(s[21]) | uint16(s[22])<<8
	for i, p := range []*bool{&v.t1Armed, &v.t1Reload, &v.pb7, &v.t2Armed, &v.ca1, &v.cb1,
		&v.ca2In, &v.cb2In, &v.ca2Out, &v.cb2Out, &v.ca2Pulse, &v.cb2Pulse} {
		*p = flags&(1<<i) != 0
	}
	v.updateIRQ()
}
