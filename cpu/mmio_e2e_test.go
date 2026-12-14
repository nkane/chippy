package cpu_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nkane/chippy/cpu"
	"github.com/nkane/chippy/loader"
	"github.com/nkane/chippy/peripheral"
)

// TestMMIOHelloDemo_E2E loads example/hello.bin under a MMIO bus that
// routes $F001 writes to a TextOutput peripheral, and verifies the
// peripheral's buffer ends with "HELLO\n" — covering the acceptance
// criterion for issue #16.
func TestMMIOHelloDemo_E2E(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Skip("can't locate test file")
	}
	bin := filepath.Join(filepath.Dir(thisFile), "..", "..", "example", "hello.bin")

	ram := cpu.NewRAM()
	if _, err := loader.Load(ram, bin, loader.Options{Addr: 0x8000}); err != nil {
		t.Skipf("hello.bin not built (run `make -C example hello.bin`): %v", err)
	}

	mmio := cpu.NewMMIO(ram)
	out := peripheral.NewTextOutput(0xF001)
	if err := mmio.Register(out); err != nil {
		t.Fatalf("Register: %v", err)
	}

	c := cpu.New(mmio)
	for i := 0; i < 200 && !c.Halted; i++ {
		c.Step()
	}
	if !c.Halted {
		t.Fatalf("program never halted; PC=%04X", c.PC)
	}

	// hello.s emits "HELLO" + CR; the peripheral translates CR to LF.
	if got := out.String(); got != "HELLO\n" {
		t.Fatalf("output = %q, want %q", got, "HELLO\n")
	}

	// Bytes that went to MMIO must NOT have leaked into RAM.
	if ram.Data[0xF001] != 0 {
		t.Fatalf("RAM at $F001 should be untouched; got %02X", ram.Data[0xF001])
	}
}

// TestMMIOVIATimerIRQ_E2E runs a 6522 T1 free-run interrupt loop through
// MMIO: the per-instruction Ticker fan-out advances the timer and the VIA
// drives the CPU IRQ line via IRQSink.
//
//	$8000: LDA #$40 / STA $600B  ; ACR: T1 free-run
//	       LDA #$C0 / STA $600E  ; IER: enable T1
//	       LDA #$64 / STA $6004  ; T1 latch low = 100
//	       LDA #$00 / STA $6005  ; T1 latch high, start (period 102)
//	       CLI
//	idle:  NOP / JMP idle
//	$9000: INC $10 / BIT $6004 / RTI  ; count, ack T1
func TestMMIOVIATimerIRQ_E2E(t *testing.T) {
	ram := cpu.NewRAM()
	ram.Load(0x8000, []byte{
		0xA9, 0x40, 0x8D, 0x0B, 0x60,
		0xA9, 0xC0, 0x8D, 0x0E, 0x60,
		0xA9, 0x64, 0x8D, 0x04, 0x60,
		0xA9, 0x00, 0x8D, 0x05, 0x60,
		0x58,
		0x4C, 0x15, 0x80, // idle: JMP * (SelfJumpIdles keeps it running, #551)
	})
	ram.Load(0x9000, []byte{0xE6, 0x10, 0x2C, 0x04, 0x60, 0x40})
	ram.Load(cpu.VecReset, []byte{0x00, 0x80})
	ram.Load(cpu.VecIRQ, []byte{0x00, 0x90})

	mmio := cpu.NewMMIO(ram)
	via := peripheral.NewVIA(0x6000)
	if err := mmio.Register(via); err != nil {
		t.Fatalf("Register: %v", err)
	}
	c := cpu.New(mmio)
	c.SelfJumpIdles = true
	via.SetIRQ(c)

	start := c.Cycles
	for c.Cycles-start < 1100 && !c.Halted {
		c.Step()
	}
	// ~1073 cycles after the T1 start at period 102 -> 10 timeouts; allow
	// one either side for instruction-boundary recognition.
	if n := ram.Read(0x10); n < 9 || n > 11 {
		t.Fatalf("T1 IRQs serviced = %d, want ~10", n)
	}
}

// TestMMIOKeyboard_E2E uses a tiny inline program to verify the keyboard
// status/data path through MMIO without depending on an assembled .bin.
//
// Program (at $8000):
//
//	loop:  LDA $F005       ; AD 05 F0  ; poll status (bit7 = key ready)
//	       BPL loop        ; 10 FB     ; loop while bit7 clear
//	       LDA $F004       ; AD 04 F0  ; read data — clears ready
//	       STA $0010       ; 85 10     ; store at $0010 so the test can assert
//	stop:  JMP stop        ; 4C 0A 80
//
// Push a key, run the program, expect $0010 = key | 0x80.
func TestMMIOKeyboard_E2E(t *testing.T) {
	ram := cpu.NewRAM()
	prog := []byte{
		0xAD, 0x05, 0xF0, // LDA $F005
		0x10, 0xFB, //       BPL loop  (-5)
		0xAD, 0x04, 0xF0, // LDA $F004
		0x85, 0x10, //       STA $10
		0x4C, 0x0A, 0x80, // JMP $800A  (stop:)
	}
	ram.Load(0x8000, prog)
	ram.Write(cpu.VecReset, 0x00)
	ram.Write(cpu.VecReset+1, 0x80)

	mmio := cpu.NewMMIO(ram)
	kb := peripheral.NewKeyboardInput(0xF004, 0xF005)
	if err := mmio.Register(kb); err != nil {
		t.Fatalf("Register: %v", err)
	}

	c := cpu.New(mmio)
	// Push 'Q' before stepping — program polls and reads on first ready.
	kb.Push('Q')

	for i := 0; i < 200 && !c.Halted; i++ {
		c.Step()
	}
	if !c.Halted {
		t.Fatalf("program never halted; PC=%04X", c.PC)
	}
	if got := ram.Read(0x0010); got != ('Q' | 0x80) {
		t.Fatalf("$0010 = %02X, want %02X", got, byte('Q')|0x80)
	}
	if kb.Ready() {
		t.Fatalf("keyboard Ready should have drained on data read")
	}
}
