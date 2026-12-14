package cpu

import "testing"

// cliJmpSelf is CLI ; JMP $8001 — enable interrupts, then idle on a self-jump.
var cliJmpSelf = []byte{0x58, 0x4C, 0x01, 0x80}

// The debugger heuristic is the default: a self-jump halts, so test-ROM
// traps still end a run (#551).
func TestSelfJump_HaltsByDefault(t *testing.T) {
	c, _ := newTestCPUVariant(VariantNMOS, cliJmpSelf)
	c.Step() // CLI
	c.Step() // JMP *
	if !c.Halted {
		t.Fatal("self-jump should halt when SelfJumpIdles is off")
	}
}

// With SelfJumpIdles and FlagI clear the self-jump is an idle loop: every
// Step re-executes it and hands its 3 cycles to the bus Ticker.
func TestSelfJump_IdlesWithClockRunning(t *testing.T) {
	ram := NewRAM()
	ram.Load(0x8000, cliJmpSelf)
	ram.Load(VecReset, []byte{0x00, 0x80})
	bus := &fakeTicker{ram: ram}
	c := New(bus)
	c.SelfJumpIdles = true

	c.Step() // CLI
	before := bus.total
	for i := 0; i < 10; i++ {
		if got := c.Step(); got != 3 {
			t.Fatalf("idle self-jump Step returned %d cycles, want 3", got)
		}
		if c.Halted || c.PC != 0x8001 {
			t.Fatalf("idle self-jump: Halted=%v PC=%04X", c.Halted, c.PC)
		}
	}
	if got := bus.total - before; got != 30 {
		t.Fatalf("ticker saw %d idle cycles, want 30", got)
	}
}

// With FlagI set no IRQ can leave the loop, so it still halts.
func TestSelfJump_HaltsWhenIRQMasked(t *testing.T) {
	c, _ := newTestCPUVariant(VariantNMOS, []byte{0x78, 0x4C, 0x01, 0x80}) // SEI ; JMP *
	c.SelfJumpIdles = true
	c.Step() // SEI
	c.Step() // JMP *
	if !c.Halted {
		t.Fatal("self-jump with FlagI set should halt even with SelfJumpIdles")
	}
}

// The case #551 is about: a timer peripheral ticked by the idle loop raises
// the IRQ, the handler runs, and RTI lands back in the idle loop.
func TestSelfJump_IdleLoopServicesTickedIRQ(t *testing.T) {
	ram := NewRAM()
	ram.Load(0x8000, cliJmpSelf)
	ram.Load(0x9000, []byte{0xE6, 0x10, 0x40}) // INC $10 ; RTI
	ram.Load(VecReset, []byte{0x00, 0x80})
	ram.Load(VecIRQ, []byte{0x00, 0x90})
	bus := &irqAfterTicker{fakeTicker: fakeTicker{ram: ram}, after: 20}
	c := New(bus)
	c.SelfJumpIdles = true
	bus.cpu = c

	for i := 0; i < 100 && c.PC != 0x9000; i++ {
		c.Step()
	}
	if c.PC != 0x9000 {
		t.Fatalf("timer IRQ never reached the idle loop; PC=%04X Halted=%v ticked=%d", c.PC, c.Halted, bus.total)
	}
	c.ClearIRQSource("timer")
	c.Step() // INC $10
	c.Step() // RTI
	if c.PC != 0x8001 || ram.Read(0x10) != 1 {
		t.Fatalf("after RTI: PC=%04X $10=%d, want back in idle loop with one IRQ", c.PC, ram.Read(0x10))
	}
	c.Step()
	if c.Halted {
		t.Fatal("idle loop halted after returning from the handler")
	}
}

// The 65816 core applies the same rule.
func TestSelfJump_65816IdlesWhenEnabled(t *testing.T) {
	c, _ := new816(cliJmpSelf...)
	c.SelfJumpIdles = true
	c.Step() // CLI
	c.Step() // JMP *
	if c.Halted {
		t.Fatal("65816 self-jump with SelfJumpIdles + FlagI clear should not halt")
	}

	d, _ := new816(cliJmpSelf...)
	d.Step()
	d.Step()
	if !d.Halted {
		t.Fatal("65816 self-jump should halt by default")
	}
}
