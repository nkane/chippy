package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nkane/chippy/cpu"
	"github.com/nkane/chippy/internal/tui"
	"github.com/nkane/chippy/loader"
	"github.com/nkane/chippy/peripheral"
	"github.com/nkane/chippy/symbols"
	"github.com/nkane/chippy/trace"
)

// The CPU drives a peripheral's interrupt line: *cpu.CPU satisfies the
// peripheral IRQ surface the 6551 ACIA uses (#531).
var _ peripheral.IRQSink = (*cpu.CPU)(nil)

func main() {
	var (
		romPath     = flag.String("rom", "", "program to load (.bin .prg .hex .o)")
		loadAddr    = flag.Uint("addr", 0x8000, "load address for raw .bin (ignored for .prg/.hex/.o)")
		resetVec    = flag.Uint("reset", 0, "reset vector override (0 = use file's existing vector or load address)")
		cfg         = flag.String("cfg", "", "ld65 linker config (.cfg) — required when loading .o files")
		dbgPath     = flag.String("dbg", "", "cc65 .dbg symbol file (auto-detected as <rom>.dbg if omitted)")
		cpuFlag     = flag.String("cpu", "nmos", "CPU variant: nmos | 65c02 | nes | 65816 (full WDC 65C816, emulation + native)")
		tracePath   = flag.String("trace", "", "write per-instruction execution trace to this file")
		runOnStart  = flag.Bool("run-on-start", false, "start the CPU running instead of paused (pair with -trace for non-interactive capture)")
		dapMode     = flag.String("dap", "", "run as a Debug Adapter Protocol server instead of the TUI: 'stdio' or 'tcp:PORT'")
		dapAttach   = flag.String("dap-attach", "", "connect out to a remote DAP server (tcp:HOST:PORT) and open the TUI in attach mode")
		nessyROM    = flag.String("nessy", "", "spawn nessy with this iNES ROM + attach the TUI to it (paused at reset)")
		nessyBinary = flag.String("nessy-binary", "", "path to the nessy binary (overrides $PATH lookup + chippy-sibling fallback)")
		textBufCap  = flag.Int("text-buf-cap", peripheral.DefaultTextOutputCap, "TextOutput ($F001) buffer cap in bytes; 0 = unbounded")
		aciaBase    = flag.String("acia", "", "map a 6551 ACIA (serial UART) at this base address, e.g. $5000 (the Ben Eater kit convention); empty = off. Coexists with the $F001/$F004 devices.")
		viaBase     = flag.String("via", "", "map a 6522 VIA (ports, timers, shift register) at this base address, e.g. $6000 (the Ben Eater kit convention); empty = off. Timer/CA/CB interrupts reach the CPU IRQ line.")
		theme       = flag.String("theme", "", "color palette: default (Catppuccin Mocha) | mocha | macchiato | frappe | latte | neon | protan | tritan | mono. NO_COLOR=1 forces mono.")
		traceReplay = flag.String("trace-replay", "", "open a prior trace file in replay mode (step keys scroll through recorded frames; CPU stays paused)")
		traceDiff   = flag.String("diff", "", "with -trace-replay: load a second trace and mark the first cycle where the two runs diverge (press d to toggle the side-by-side view)")
	)
	flag.Parse()

	// Mode-flag mutual-exclusion. The four entry points (TUI / -dap /
	// -dap-attach / -nessy) each consume the whole process; pairing
	// any two of them is a configuration error.
	exclusive := 0
	for _, set := range []bool{*dapMode != "", *dapAttach != "", *nessyROM != ""} {
		if set {
			exclusive++
		}
	}
	if exclusive > 1 {
		fmt.Fprintln(os.Stderr, "chippy: -dap, -dap-attach, and -nessy are mutually exclusive")
		os.Exit(2)
	}
	if *dapMode != "" {
		runDAP(*dapMode)
		return
	}
	if *dapAttach != "" {
		if *romPath != "" {
			fmt.Fprintln(os.Stderr, "chippy: -rom and -dap-attach are mutually exclusive (attach mode reads state from the remote)")
			os.Exit(2)
		}
		runDAPAttach(*dapAttach)
		return
	}
	if *nessyROM != "" {
		if *romPath != "" {
			fmt.Fprintln(os.Stderr, "chippy: -rom and -nessy are mutually exclusive (the nessy ROM is the program)")
			os.Exit(2)
		}
		runNessyLauncher(*nessyROM, *nessyBinary)
		return
	}

	variant := cpu.VariantNMOS
	switch strings.ToLower(*cpuFlag) {
	case "nmos", "6502":
		variant = cpu.VariantNMOS
	case "65c02", "cmos", "cmos65c02":
		variant = cpu.VariantCMOS65C02
	case "nes", "2a03", "ricoh":
		variant = cpu.VariantNES
	case "65816", "65c816", "w65816":
		variant = cpu.VariantW65816
	default:
		fmt.Fprintf(os.Stderr, "unknown -cpu value %q (want nmos | 65c02 | nes | 65816)\n", *cpuFlag)
		os.Exit(2)
	}

	ram := cpu.NewRAM()

	// MMIO bus sits between WBus and RAM. Peripherals registered here
	// intercept reads/writes to their claimed regions; everything else
	// falls through to RAM. Note: the loader and the reset-vector helpers
	// below write directly to `ram`, deliberately bypassing MMIO, so a
	// program loaded at $F001 would land in RAM and never reach the
	// peripheral — peripherals live in addresses no ROM should occupy.
	mmio := cpu.NewMMIO(ram)
	textOut := peripheral.NewTextOutputWithCap(0xF001, *textBufCap)
	keyIn := peripheral.NewKeyboardInput(0xF004, 0xF005)
	if err := mmio.Register(textOut); err != nil {
		fmt.Fprintln(os.Stderr, "register text output:", err)
		os.Exit(1)
	}
	if err := mmio.Register(keyIn); err != nil {
		fmt.Fprintln(os.Stderr, "register keyboard:", err)
		os.Exit(1)
	}

	var acia *peripheral.ACIA
	if *aciaBase != "" {
		base, err := parseHex16(*aciaBase)
		if err != nil {
			fmt.Fprintf(os.Stderr, "chippy: -acia %q: %v\n", *aciaBase, err)
			os.Exit(2)
		}
		acia = peripheral.NewACIA(base)
		if err := mmio.Register(acia); err != nil {
			fmt.Fprintln(os.Stderr, "register acia:", err)
			os.Exit(1)
		}
	}

	var via *peripheral.VIA
	if *viaBase != "" {
		base, err := parseHex16(*viaBase)
		if err != nil {
			fmt.Fprintf(os.Stderr, "chippy: -via %q: %v\n", *viaBase, err)
			os.Exit(2)
		}
		via = peripheral.NewVIA(base)
		if err := mmio.Register(via); err != nil {
			fmt.Fprintln(os.Stderr, "register via:", err)
			os.Exit(1)
		}
	}

	c := cpu.NewVariant(mmio, variant)
	if acia != nil {
		acia.SetIRQ(c) // receiver interrupts reach the CPU IRQ line
	}
	if via != nil {
		via.SetIRQ(c)
	}
	// An interrupt-capable peripheral means `loop: jmp loop` is an idle loop
	// waiting for its IRQ, not the end of the program (#551).
	c.SelfJumpIdles = acia != nil || via != nil

	tracer := cpu.NewFileTracer()
	c.Tracer = tracer
	defer func() { _ = tracer.Close() }()
	if *tracePath != "" {
		if err := tracer.SetPath(*tracePath); err != nil {
			fmt.Fprintln(os.Stderr, "trace:", err)
			os.Exit(1)
		}
		tracer.Enable()
	}

	// Wrap the bus with WBus so memory watchpoints can intercept reads/writes.
	// We construct CPU on MMIO first (to keep cpu.New's signature simple),
	// then swap c.Bus to the wrapper. WithWBus attaches the CPU pointer and
	// hands the watch map to the wrapper.
	wbus := tui.NewWBus(mmio)
	c.SetBus(wbus)

	// The 65816 core reads/writes through a 24-bit bus. Banked24 routes bank 0
	// through the 16-bit MMIO/watchpoint chain (so peripherals, watchpoints, and
	// the TUI's bank-0 panels stay accurate) and backs banks 1-255 with real
	// storage, so a program that touches a bank ≠ 0 reaches distinct memory
	// instead of aliasing onto bank 0 (#505).
	var banked *cpu.Banked24
	if variant == cpu.VariantW65816 {
		banked = cpu.NewBanked24(wbus)
		c.SetBus24(banked)
	}

	var loaded *loader.Result
	if *romPath != "" {
		var err error
		loaded, err = loader.Load(ram, *romPath, loader.Options{
			Addr:      uint16(*loadAddr),
			LinkerCfg: *cfg,
			Bus24:     banked,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "load:", err)
			os.Exit(1)
		}
	} else {
		// Built-in demo at $8000.
		demo := []byte{
			0xA9, 0x00, // LDA #$00
			0xAA,       // TAX
			0xE8,       // INX
			0x8A,       // TXA
			0x69, 0x01, // ADC #$01
			0x4C, 0x02, 0x80, // JMP $8002
		}
		ram.Load(0x8000, demo)
		loaded = &loader.Result{LoadAddr: 0x8000, Size: len(demo), Format: "demo"}
	}

	// Reset vector resolution:
	//   1. -reset flag wins
	//   2. otherwise leave whatever the binary already wrote into $FFFC/D
	//   3. if those bytes are still zero (untouched), fall back to load addr
	switch {
	case *resetVec != 0:
		ram.Write(cpu.VecReset, byte(*resetVec))
		ram.Write(cpu.VecReset+1, byte(*resetVec>>8))
	case ram.Read(cpu.VecReset) == 0 && ram.Read(cpu.VecReset+1) == 0:
		ram.Write(cpu.VecReset, byte(loaded.LoadAddr))
		ram.Write(cpu.VecReset+1, byte(loaded.LoadAddr>>8))
	}

	// Symbol table: explicit -dbg, sibling auto-detect, or ld65-produced .dbg.
	var syms *symbols.Table
	dbg := *dbgPath
	if dbg == "" {
		if loaded.LinkedBin != "" {
			dbg = symbols.SiblingDbg(loaded.LinkedBin)
		}
		if dbg == "" && *romPath != "" {
			dbg = symbols.SiblingDbg(*romPath)
		}
	}
	if dbg != "" {
		t, err := symbols.LoadDbg(dbg)
		if err != nil {
			fmt.Fprintln(os.Stderr, "warning: load dbg:", err)
		} else {
			syms = t
		}
	}

	// Source map (PC -> file:line) from same .dbg file.
	var srcMap *symbols.SourceMap
	if dbg != "" {
		sm, err := symbols.LoadSourceMap(dbg)
		if err != nil {
			fmt.Fprintln(os.Stderr, "warning: load source map:", err)
		} else {
			srcMap = sm
		}
	}

	var replay, diffReplay *trace.Replay
	if *traceReplay != "" {
		replay = mustParseTrace(*traceReplay, "trace-replay")
	}
	if *traceDiff != "" {
		if *traceReplay == "" {
			fmt.Fprintln(os.Stderr, "-diff requires -trace-replay")
			os.Exit(1)
		}
		diffReplay = mustParseTrace(*traceDiff, "diff")
	}

	model := tui.New(c, ram).
		WithWBus(wbus).
		WithTextOutput(textOut).
		WithKeyboard(keyIn).
		WithACIA(acia).
		WithVIA(via).
		WithTracer(tracer).
		WithHistoryPath(tui.DefaultHistoryPath()).
		WithRunOnStart(*runOnStart).
		WithTheme(*theme).
		WithTraceReplay(replay).
		WithReplayDiff(diffReplay).
		WithBanked24(banked)
	if syms != nil {
		model = model.WithSymbols(syms)
	}
	if srcMap != nil {
		model = model.WithSourceMap(srcMap)
	}
	if *romPath != "" {
		model = model.WithStatePath(tui.DefaultStatePath(*romPath))
	}

	p := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// parseHex16 parses a 16-bit address written as `$XXXX`, `0xXXXX`, or bare
// hex `XXXX`. Used by -acia and -via.
func parseHex16(s string) (uint16, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "$")
	s = strings.TrimPrefix(strings.ToLower(s), "0x")
	v, err := strconv.ParseUint(s, 16, 16)
	if err != nil {
		return 0, fmt.Errorf("not a 16-bit hex address")
	}
	return uint16(v), nil
}

// mustParseTrace opens and parses a trace file, exiting with a labelled
// error on failure. label names the flag in diagnostics ("trace-replay" /
// "diff").
func mustParseTrace(path, label string) *trace.Replay {
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", label, err)
		os.Exit(1)
	}
	defer f.Close()
	rep, err := trace.Parse(f)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", label, err)
		os.Exit(1)
	}
	return rep
}
