package tui

import (
	"strings"
	"testing"

	"github.com/nkane/chippy/cpu"
	"github.com/nkane/chippy/peripheral"
)

// The VIA's timers advance through the bus Ticker chain the binary builds:
// CPU → WBus → MMIO → VIA.
func TestVIA_TicksThroughWBus(t *testing.T) {
	ram := cpu.NewRAM()
	ram.Load(0x8000, []byte{0xEA, 0x4C, 0x00, 0x80}) // nop / jmp $8000
	ram.Load(cpu.VecReset, []byte{0x00, 0x80})
	mmio := cpu.NewMMIO(ram)
	via := peripheral.NewVIA(0x6000)
	if err := mmio.Register(via); err != nil {
		t.Fatal(err)
	}
	c := cpu.New(mmio)
	c.SetBus(NewWBus(mmio))
	via.SetIRQ(c)

	via.Write(0x6004, 0xFF)
	via.Write(0x6005, 0x00) // T1 = $00FF
	for range 10 {
		c.Step()
	}
	if got := via.Peek(0x6004); got == 0xFF {
		t.Fatalf("T1C-L = %02X: timer did not tick through WBus", got)
	}
}

func TestVIA_SnapshotRoundTripAndCommand(t *testing.T) {
	m, _ := stateTestModel(t)
	via := peripheral.NewVIA(0x6000)
	mm := m.WithVIA(via)

	if got := mm.runCommand("via"); !strings.HasPrefix(got, "VIA $6000") {
		t.Fatalf(":via = %q", got)
	}
	if got := m.runCommand("via"); !strings.Contains(got, "no VIA") {
		t.Fatalf(":via without VIA = %q", got)
	}

	via.Write(0x6002, 0xFF)
	via.Write(0x6000, 0x42)
	var snap cpu.Snapshot
	mm.captureperipherals(&snap)
	if _, ok := snap.Peripherals["$6000"]; !ok {
		t.Fatal("VIA state not captured under its base key")
	}
	via.Write(0x6000, 0x99)
	mm.restoreperipherals(snap)
	if got := via.PortB(); got != 0x42 {
		t.Fatalf("PortB after restore = %02X want 42", got)
	}
}

// A WAI-ing CPU is Waiting, not Halted: the status line says so and the
// run keys keep working (#542).
func TestStatusAfterStep_WAIWaiting(t *testing.T) {
	m, _ := stateTestModel(t)
	m.CPU.PC = 0x8001
	m.CPU.Waiting = true
	m.statusAfterStep("stepped")
	if !strings.HasPrefix(m.Status, "WAI at $8000: waiting") {
		t.Fatalf("status = %q", m.Status)
	}
}

func TestStatusAfterStep_IdleSelfJump(t *testing.T) {
	m, _ := stateTestModel(t)
	m.RAM.Load(0x8010, []byte{0x4C, 0x10, 0x80}) // JMP $8010
	m.CPU.PC = 0x8010
	m.CPU.P &^= cpu.FlagI

	m.statusAfterStep("stepped")
	if m.Status != "stepped" {
		t.Fatalf("without SelfJumpIdles status = %q, want plain", m.Status)
	}
	m.CPU.SelfJumpIdles = true
	m.statusAfterStep("stepped")
	if !strings.HasPrefix(m.Status, "idle loop at $8010: waiting") {
		t.Fatalf("status = %q", m.Status)
	}
}
