# chippy — Claude instructions

Go-based TUI 6502 emulator + debugger (Bubble Tea, Lipgloss). Targets ca65/cc65 toolchain. See `docs/context.md` for architecture deep-dive.

## Authorship
- I am the sole author. **Do not** add `Co-Authored-By: Claude` trailers to commit messages.
- **Do not** add "🤖 Generated with Claude Code" footers to PR bodies.

## Branch & PR flow
- One GitHub issue → branch `feat/<short-name>` off `main`.
- Conventional Commits: `feat:`, `fix:`, `docs:`, `ci:`, `test:`, `refactor:`, `chore:` — these feed `.goreleaser.chippy.yml` changelog grouping.
- PR body ends with `Closes #N`.
- Squash-merge with `--delete-branch`. Defer follow-ups by filing new issues.

## Release tag scheme
- chippy ships under bare `vX.Y.Z` tags. Goreleaser via `.goreleaser.chippy.yml` (last released: `v1.13.0` — ADR 0016: 65816 ABORT interrupt, boundary-recognized (#518, closes epic #517); Catppuccin Mocha default theme + true-color GIFs; 6551 ACIA (`-acia`, #531/#535) and 6522 VIA (`-via`, `:via`, #530/#541) peripherals; every elapsed cycle ticks the bus + WAI is a `Waiting` state, not `Halted` (#542); Go toolchain pinned in `go.mod` + weekly CI (#547). v1.12.0 — ADR 0015 65816 tail (epic #517): playground bank selector — `jsReadMem`/`jsDisasm` 24-bit + web `bank` input (#521); pinned cross-bank disassembly + `:da $BB:XXXX` command, `DisasmAnchorBank`/`disasmBank()` (#520); hardware-interrupt per-cycle bus trace — `serviceInterrupt816` emits the 2 leading internal cycles, validated by `cpu/interrupt816_test.go` against a hand-authored WDC reference (#519). Only #518 (ABORT) remains, parked (no abort source). v1.11.0 — ADR 0014 65816 tail: hardware interrupt handling (`serviceInterrupt816`, #511 — native/emulation IRQ/NMI vectors, PBR push, D-clear, bus24), remote 65816 bank reads over DAP (#510 — `RemoteSource` fetches banks >0 lazily over the wire), and 65816 in the WASM playground (#514) + native-mode demo `hello816.bin` (#515). v1.10.0 — ADR 0013 bank-aware 24-bit bus for the 65816 (`cpu.Banked24`, #505): kills the bank-0 mirror — bank 0 routes through the 16-bit MMIO/WBus/RAM chain, banks 1-255 get a flat 16 MB store; Intel HEX type-04 loads into banks >0, DAP/TUI bank-aware (`:bank N`, `$BB:XXXX`), plus cross-bank PBR-relative disassembly (#507). v1.9.0 — ADR 0012 accuracy tail: per-cycle 65816 bus trace (`TestHarte65816BusTrace`, #495) — chunks 2–4 + full pin-string validation (all 256 opcodes both modes, addr + value + 8 pin bits VDA/VPA/VPB/RWB/E/M/X/MLB, stricter than the 6502/65C02 traces; four skips: WAI/STP/MVN/MVP). v1.8.0 — ADR 0011 accuracy tail: 2A03 DMA-read open-bus seam (`DmaReadBus`, #481), then the DMC-DMA steal-timing fixes that close `dmc_dma_during_read4` / nessy #20 — `idle()` polls `ProcessPendingDma` so a halt drains on the taken-branch dummy-read cycle (4-cycle steal) + true-cycle `getCycle` (#493/#494/#497); plus 65816 per-cycle bus trace chunk 1 (#495). v1.7.0 — epic #458: full Tom Harte-validated WDC 65C816 core (#456, 256 opcodes, emulation + native), TUI-via-DAP render+control flip (#461/#471), freeze beyond RAM (#463), DAP data breakpoints + setVariable (#453/#454), 65C02 per-cycle bus trace (#455/#475), hosted WASM playground (#457). v1.6.0 — accuracy tail + debugger UX cleanup, epic #438: 238/238 6502 bus-exact, 65C02 Tom Harte, struct overlay watch, DAP array children, chippy-state dirtyRanges, goreleaser cask. v1.5.0 — DAP onramp + complete CPU ROM coverage, epic #402; host debug hooks, epic #419. nessy carved out into [github.com/nkane/nessy](https://github.com/nkane/nessy) post-v1.2.0; VS Code extension removed v1.4.1).
- Full process in [`docs/RELEASE.md`](docs/RELEASE.md).
- **Every release gets an ADR.** Cutting a tag includes adding `docs/adr/NNNN-vX.Y.Z.md` (next sequence number) capturing that release's decisions, and a row in `docs/adr/README.md`. The tag does not go out without it.

## Docs are part of every PR (not a follow-up)
Every PR ships with the documentation changes its diff implies. Update **in the same PR**, never as a separate cleanup:

- **`README.md`** — when CLI flags, install instructions, or user-facing behavior change. Flag tables, examples, and the feature list must stay accurate.
- **`docs/context.md`** — the architecture / progress / decisions handoff doc. When a PR merges, move the issue from "Open issues" to "Merged PRs of note", drop any "in progress" stubs that referred to it, and add an architecture section if the PR introduced a new subsystem (e.g. MMIO, trace).
- **TUI help modal** (`internal/tui/model.go` `helpModal()`) — when a new `:command`, keybinding, or panel ships.
- **Code-level doc comments** — when an exported type/function changes shape or contract.
- **`docs/adr/`** — when the PR embeds an architectural decision (a choice with trade-offs, a new abstraction / extension seam / pattern, a protocol or dependency change, or a reversal). Add or update an ADR (Context / Decision / Consequences) in the same PR; fold per-release decisions into that release's ADR. Mechanical fixes/refactors don't need one. ADRs are numbered `docs/adr/NNNN-*.md` with an index in `docs/adr/README.md`.
- **This file (`CLAUDE.md`)** — when load-bearing invariants change, or when a convention itself changes.

A PR that adds a feature without updating its docs is incomplete. Reviewers will flag it; pre-empt by updating in the same diff.

**Blog.** Every piece of work also gets a long-form post on the blog (`nkane/nkane.github.io`, Astro): `src/content/posts/YYYY-MM-DD-slug.md` with `title` / `description` / `pubDate` / `tags` frontmatter. Future-dated posts don't render, and the slug drops dots (`v1.13` → `v113` in the built URL). Ship it as a separate PR in that repo, in the retrospective style of the existing chippy / nessy posts, and link the chippy PR from the post. Each release gets its own release post.

## Quality bar (must pass before commit)
- `go build ./...`
- `go test -race -count=1 ./...`
- `golangci-lint run ./...`
- Persistence files (`~/.chippy/state-<rom>.json`) follow the v1 freeze contract in [`docs/state-format.md`](docs/state-format.md). v1 writers include `schemaVersion: 1`. New fields stay optional inside v1.x; semantic changes or removals require bumping `StateSchemaVersion` + a migration. The `TestLoadState_GoldenV1` test pins `internal/tui/testdata/state-v1.json` — update both whenever the format changes.

## Go toolchain in CI
CI, Pages and release all install Go from `go.mod` (`go-version-file: go.mod`; `setup-go` uses the `toolchain` directive, falling back to `go`). Never float to `go-version: 'stable'`: golangci-lint is pinned in `ci.yml` and can't read a newer Go's export data, so a floating Go breaks lint on unrelated PRs (#544/#545/#547). Bump the `toolchain` line and the golangci-lint `version` **together, in one PR**. `ci.yml` also runs weekly on a `schedule` so drift shows up even when the repo is idle.

## Code style
- No comments explaining WHAT well-named code already says. Only non-obvious WHY.
- No backwards-compat shims for in-tree code I control. Just change it.
- Prefer editing existing files over creating new ones.
- Keep TUI responsive — every `Update` key path returns a `tea.Cmd`.

## Load-bearing invariants (don't break without flagging)
- CMOS opcode table init relies on Go `init()` lex order: `opcodes.go` < `opcodes_cmos.go` < `opcodes_illegal.go`. Renaming these files breaks the CMOS table.
- `cpu.Step()` services interrupts at the instruction boundary, then executes one opcode. Returns total cycles (incl. branch extras via `extraCycles` and interrupt service). Every Step that elapses cycles hands them to the bus `Ticker` via `tickBus` (opcodes, interrupt service, 65816, WAI idle); the NES per-cycle path ticks per access instead. WAI sets `Waiting` (clock keeps running, 1 cycle/Step), not `Halted` — run loops must keep stepping through it. The self-jump → `Halted` heuristic (non-NES) is skipped when `CPU.SelfJumpIdles` is set and FlagI is clear (`cmd/chippy` sets it under `-via`/`-acia`, #551); harnesses leave it off so `jmp *` traps still halt.
- MMIO bus chain: `CPU → tui.WBus → cpu.MMIO → cpu.RAM`. The loader and reset-vector helpers write directly to `RAM`, deliberately bypassing MMIO.

## When in doubt
- Ask before destructive git ops (force-push, reset --hard, branch -D).
- Ask before scope creep — bug fixes don't need cleanup; one-shot tasks don't need helpers.
