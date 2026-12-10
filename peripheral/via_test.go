package peripheral

import (
	"bytes"
	"testing"
)

const viaBase = 0x6000

func newTestVIA() (*VIA, *fakeIRQ) {
	v := NewVIA(viaBase)
	irq := &fakeIRQ{}
	v.SetIRQ(irq)
	return v, irq
}

func TestVIA_PortsThroughDDR(t *testing.T) {
	v, _ := newTestVIA()
	v.Write(viaBase+2, 0xF0) // DDRB: high nibble output
	v.Write(viaBase+0, 0xAA) // ORB
	v.SetPortBInput(0x5F)
	if got := v.Read(viaBase + 0); got != 0xAF {
		t.Fatalf("IRB = %02X want AF (output A0 | input 0F)", got)
	}
	v.Write(viaBase+3, 0xFF) // DDRA all output
	v.Write(viaBase+1, 0x3C)
	if got := v.PortA(); got != 0x3C {
		t.Fatalf("PortA = %02X want 3C", got)
	}
	v.Write(viaBase+0xF, 0x99) // ORA no-handshake
	if got := v.Peek(viaBase + 1); got != 0x99 {
		t.Fatalf("ORA via $F = %02X want 99", got)
	}
}

func TestVIA_T1OneShot(t *testing.T) {
	v, irq := newTestVIA()
	v.Write(viaBase+0xE, 0x80|viaIntT1)
	v.Write(viaBase+4, 10)
	v.Write(viaBase+5, 0) // load 10, start

	v.Tick(10) // 10 -> 0
	if irq.asserted {
		t.Fatal("T1 fired before passing zero")
	}
	v.Tick(1) // 0 -> $FFFF: timeout
	if !irq.asserted || v.Peek(viaBase+0xD) != viaIntAny|viaIntT1 {
		t.Fatalf("T1 timeout: irq=%v IFR=%02X", irq.asserted, v.Peek(viaBase+0xD))
	}
	v.Read(viaBase + 4) // T1C-L read clears the flag
	if irq.asserted {
		t.Fatal("T1C-L read should release IRQ")
	}
	v.Tick(0x20000) // one-shot: no further interrupts
	if irq.asserted {
		t.Fatal("one-shot T1 fired twice")
	}
}

func TestVIA_T1FreeRunPeriodAndPB7(t *testing.T) {
	v, irq := newTestVIA()
	v.Write(viaBase+0xB, 0xC0) // ACR: T1 free-run + PB7 output
	v.Write(viaBase+0xE, 0x80|viaIntT1)
	v.Write(viaBase+4, 4)
	v.Write(viaBase+5, 0)
	if v.PortB()&0x80 != 0 {
		t.Fatal("PB7 should go low on T1 load")
	}
	fires := 0
	var pb7 []bool
	for range 3 * 6 { // period = N+2 = 6
		v.Tick(1)
		if irq.asserted {
			fires++
			pb7 = append(pb7, v.PortB()&0x80 != 0)
			v.Write(viaBase+0xD, viaIntT1) // clear via IFR write
		}
	}
	if fires != 3 {
		t.Fatalf("free-run fires in 18 cycles = %d want 3", fires)
	}
	if !pb7[0] || pb7[1] || !pb7[2] {
		t.Fatalf("PB7 should toggle each timeout, got %v", pb7)
	}
}

func TestVIA_T2OneShotAndPulseCount(t *testing.T) {
	v, irq := newTestVIA()
	v.Write(viaBase+0xE, 0x80|viaIntT2)
	v.Write(viaBase+8, 3)
	v.Write(viaBase+9, 0)
	v.Tick(4)
	if !irq.asserted {
		t.Fatal("T2 should time out after N+1 cycles")
	}
	v.Read(viaBase + 8)
	if irq.asserted {
		t.Fatal("T2C-L read should clear T2")
	}

	v.Write(viaBase+0xB, 0x20) // pulse counting on PB6
	v.Write(viaBase+8, 2)
	v.Write(viaBase+9, 0)
	v.Tick(100) // Φ2 does not count in pulse mode
	for i := range 2 {
		if irq.asserted {
			t.Fatalf("T2 fired after %d pulses", i)
		}
		v.SetPortBInput(0x40)
		v.SetPortBInput(0x00) // falling edge
	}
	if !irq.asserted {
		t.Fatal("T2 should fire after 2 PB6 pulses")
	}
}

func TestVIA_IERAndIFR(t *testing.T) {
	v, irq := newTestVIA()
	v.Write(viaBase+4, 0)
	v.Write(viaBase+5, 0)
	v.Tick(1)
	if irq.asserted {
		t.Fatal("disabled T1 must not assert IRQ")
	}
	if v.Peek(viaBase+0xD) != viaIntT1 {
		t.Fatalf("IFR = %02X: flag sets, bit 7 stays clear while disabled", v.Peek(viaBase+0xD))
	}
	v.Write(viaBase+0xE, 0x80|viaIntT1)
	if !irq.asserted {
		t.Fatal("enabling a pending flag should assert IRQ")
	}
	if got := v.Peek(viaBase + 0xE); got != 0x80|viaIntT1 {
		t.Fatalf("IER read = %02X want C0", got)
	}
	v.Write(viaBase+0xE, viaIntT1) // bit 7 clear: disable
	if irq.asserted || v.Peek(viaBase+0xE) != 0x80 {
		t.Fatal("IER clear should drop IRQ")
	}
}

func TestVIA_CA1EdgeAndHandshake(t *testing.T) {
	v, irq := newTestVIA()
	v.Write(viaBase+0xE, 0x80|viaIntCA1)
	v.Write(viaBase+0xC, 0x08) // CA1 negative edge, CA2 handshake output
	v.SetCA1(true)
	if irq.asserted {
		t.Fatal("rising edge with negative-edge PCR should not interrupt")
	}
	v.Read(viaBase + 1)
	if v.CA2() {
		t.Fatal("ORA read in handshake mode should drive CA2 low")
	}
	v.SetCA1(false)
	if !irq.asserted || !v.CA2() {
		t.Fatalf("CA1 falling edge: irq=%v CA2=%v", irq.asserted, v.CA2())
	}
	v.Read(viaBase + 1)
	if irq.asserted {
		t.Fatal("ORA read should clear CA1")
	}
}

func TestVIA_CA2PulseAndManual(t *testing.T) {
	v, _ := newTestVIA()
	v.Write(viaBase+0xC, 0x0A) // CA2 pulse output
	v.Write(viaBase+1, 0)
	if v.CA2() {
		t.Fatal("pulse mode: CA2 low after ORA write")
	}
	v.Tick(1)
	if !v.CA2() {
		t.Fatal("pulse mode: CA2 back high after one cycle")
	}
	v.Write(viaBase+0xC, 0x0C) // manual low
	if v.CA2() {
		t.Fatal("manual-low CA2")
	}
}

func TestVIA_ShiftOutPhi2(t *testing.T) {
	v, irq := newTestVIA()
	v.Write(viaBase+0xE, 0x80|viaIntSR)
	v.Write(viaBase+0xB, 0x18) // SR mode 110: shift out under Φ2
	v.Write(viaBase+0xA, 0xA5)
	var bits []byte
	for range 16 {
		v.Tick(1)
		if v.srPhase == 2 { // a shift just happened
			b := byte(0)
			if v.CB2() {
				b = 1
			}
			bits = append(bits, b)
		}
	}
	if !bytes.Equal(bits, []byte{1, 0, 1, 0, 0, 1, 0, 1}) {
		t.Fatalf("CB2 bits = %v want A5 MSB-first", bits)
	}
	if !irq.asserted {
		t.Fatal("SR should interrupt after 8 bits")
	}
	if v.Peek(viaBase+0xA) != 0xA5 {
		t.Fatal("shift-out should rotate SR back to its value")
	}
}

func TestVIA_ShiftInExternalCB1(t *testing.T) {
	v, irq := newTestVIA()
	v.Write(viaBase+0xE, 0x80|viaIntSR)
	v.Write(viaBase+0xB, 0x0C) // SR mode 011: shift in under CB1
	v.Read(viaBase + 0xA)      // start
	for _, bit := range []bool{true, true, false, false, true, false, true, false} {
		v.SetCB2(bit)
		v.SetCB1(false)
		v.SetCB1(true) // rising edge clocks
	}
	if got := v.Peek(viaBase + 0xA); got != 0xCA {
		t.Fatalf("SR = %02X want CA", got)
	}
	if !irq.asserted {
		t.Fatal("SR should interrupt after 8 external clocks")
	}
}

func TestVIA_SnapshotRestore(t *testing.T) {
	v, irq := newTestVIA()
	v.Write(viaBase+0xB, 0x40)
	v.Write(viaBase+0xE, 0x80|viaIntT1)
	v.Write(viaBase+4, 0x34)
	v.Write(viaBase+5, 0x12)
	v.Tick(7)
	snap := v.Snapshot()

	v.Tick(0x1240) // past the timeout
	if !irq.asserted {
		t.Fatal("expected T1 to fire")
	}
	v.Restore(snap)
	if irq.asserted {
		t.Fatal("restore should re-derive the IRQ line from IFR/IER")
	}
	if got := uint16(v.Peek(viaBase+4)) | uint16(v.Peek(viaBase+5))<<8; got != 0x1234-7 {
		t.Fatalf("restored T1C = %04X want %04X", got, 0x1234-7)
	}
	if !bytes.Equal(v.Snapshot(), snap) {
		t.Fatal("snapshot round-trip mismatch")
	}

	v.Restore(nil)
	if v.Peek(viaBase+0xE) != 0x80 || v.Peek(viaBase+0xB) != 0 {
		t.Fatal("malformed restore should reset to power-on")
	}
}
