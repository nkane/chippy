//go:build ignore

// gen_via_timer hand-assembles the 6522-VIA timer-interrupt demo, verifies it
// on chippy's own 6502 core (run until a handful of T1 interrupts have fired,
// confirm port B counted them and the ticks reached the text output), and
// writes example/via_timer.bin.
//
//	go run example/gen_via_timer.go
//
// Run it in the TUI with the VIA wired at the Ben Eater address:
//
//	chippy -rom example/via_timer.bin -via '$6000' -run-on-start
//
// Each Timer 1 interrupt prints `*` in the Output pane and increments port B
// (`:via` shows PB counting).
package main

import (
	"fmt"
	"os"

	"github.com/nkane/chippy/cpu"
	"github.com/nkane/chippy/peripheral"
)

const (
	origin  = 0x8000
	viaBase = 0x6000 // Ben Eater 6502 kit convention
	textOut = 0xF001

	viaORB  = viaBase + 0x0
	viaDDRB = viaBase + 0x2
	viaT1CL = viaBase + 0x4
	viaT1CH = viaBase + 0x5
	viaACR  = viaBase + 0xB
	viaIER  = viaBase + 0xE

	period  = 50000 // T1 latch; interrupts every period+2 cycles
	idleOff = 0x1F  // idle loop offset from origin
	irqOff  = 0x22  // IRQ handler offset from origin
)

func main() {
	img := make([]byte, 0x8000) // $8000-$FFFF
	lo := func(a int) byte { return byte(a & 0xFF) }
	hi := func(a int) byte { return byte(a >> 8) }

	// See example/via_timer.s for the annotated source.
	prog := []byte{
		0x78,       // sei
		0xD8,       // cld
		0xA2, 0xFF, // ldx #$FF
		0x9A,       // txs
		0xA9, 0xFF, // lda #$FF
		0x8D, lo(viaDDRB), hi(viaDDRB), // sta DDRB     ; port B all outputs
		0xA9, 0x40, // lda #$40
		0x8D, lo(viaACR), hi(viaACR), // sta ACR      ; T1 free-run
		0xA9, 0xC0, // lda #$C0
		0x8D, lo(viaIER), hi(viaIER), // sta IER      ; enable T1 interrupt
		0xA9, lo(period),
		0x8D, lo(viaT1CL), hi(viaT1CL), // sta T1C-L
		0xA9, hi(period),
		0x8D, lo(viaT1CH), hi(viaT1CH), // sta T1C-H    ; load + start
		0x58, // cli
		// idle ($801F): `jmp *`. With a VIA wired, SelfJumpIdles keeps it
		// running as an idle loop instead of halting (#551).
		0x4C, lo(origin + idleOff), hi(origin + idleOff), // jmp idle
		// irq ($8022):
		0x48,                           // pha
		0x2C, lo(viaT1CL), hi(viaT1CL), // bit T1C-L    ; ack T1
		0xEE, lo(viaORB), hi(viaORB), // inc ORB      ; count on port B
		0xA9, '*', // lda #'*'
		0x8D, lo(textOut), hi(textOut), // sta $F001
		0x68, // pla
		0x40, // rti
	}
	if len(prog) != irqOff+14 {
		fmt.Fprintf(os.Stderr, "layout drift: program is %d bytes\n", len(prog))
		os.Exit(1)
	}
	copy(img, prog)

	vec := func(off, target int) { img[off], img[off+1] = lo(target), hi(target) }
	vec(0x7FFA, origin)        // NMI
	vec(0x7FFC, origin)        // RESET
	vec(0x7FFE, origin+irqOff) // IRQ

	if err := verify(img); err != nil {
		fmt.Fprintln(os.Stderr, "verify:", err)
		os.Exit(1)
	}
	if err := os.WriteFile("example/via_timer.bin", img, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		os.Exit(1)
	}
	fmt.Printf("wrote example/via_timer.bin (%d bytes), verified VIA T1 interrupts\n", len(img))
}

// verify runs the image with a VIA at $6000 and TextOutput at $F001 for a
// little over five T1 periods and checks five interrupts were serviced.
func verify(img []byte) error {
	const want = 5

	ram := cpu.NewRAM()
	ram.Load(origin, img)
	mmio := cpu.NewMMIO(ram)
	via := peripheral.NewVIA(viaBase)
	out := peripheral.NewTextOutput(textOut)
	for _, p := range []cpu.Peripheral{via, out} {
		if err := mmio.Register(p); err != nil {
			return err
		}
	}
	c := cpu.NewVariant(mmio, cpu.VariantNMOS)
	c.SelfJumpIdles = true // as cmd/chippy sets it when -via is wired
	via.SetIRQ(c)
	c.Reset()

	for c.Cycles < uint64(want*(period+2)+period/2) && !c.Halted {
		c.Step()
	}
	if got := out.String(); got != "*****" {
		return fmt.Errorf("text output = %q, want %d ticks", got, want)
	}
	if got := via.PortB(); got != want {
		return fmt.Errorf("port B = %d, want %d", got, want)
	}
	return nil
}
