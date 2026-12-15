; via_timer.s — 6522 VIA Timer 1 interrupt demo, Ben-Eater-kit style. Runs
; T1 in free-run mode and, on every timeout, prints `*` to the $F001 text
; output and increments port B. Run it with the VIA wired at $6000:
;
;   chippy -rom example/via_timer.bin -via '$6000' -run-on-start
;
; `:via` shows PB counting. Build the .bin first (like the ca65 demos' `make`):
;   go run example/gen_via_timer.go
;
; Demonstrates: DDRB, ACR free-run mode, IER, loading T1 via T1C-L/T1C-H,
; acknowledging T1 by reading T1C-L, and chippy's -via wiring. The idle loop
; is a plain `jmp *`: with a VIA (or ACIA) wired and interrupts enabled,
; chippy treats a self-jump as an idle loop rather than a halt, so the clock
; keeps running and T1 can interrupt it (#551). `wai` would also work on
; -cpu 65c02 (#542); on the default NMOS core $CB is a different opcode.

VIA_ORB   = $6000
VIA_DDRB  = $6002
VIA_T1CL  = $6004
VIA_T1CH  = $6005
VIA_ACR   = $600B
VIA_IER   = $600E
TEXT_OUT  = $F001

PERIOD    = 50000               ; T1 latch; interrupt every PERIOD+2 cycles

.segment "CODE"

.proc start
        sei
        cld
        ldx     #$FF
        txs
        lda     #$FF
        sta     VIA_DDRB        ; port B all outputs
        lda     #$40
        sta     VIA_ACR         ; T1 free-run (continuous interrupts)
        lda     #$C0
        sta     VIA_IER         ; set bit 6: enable T1 interrupt
        lda     #<PERIOD
        sta     VIA_T1CL
        lda     #>PERIOD
        sta     VIA_T1CH        ; latch high -> counter, timer starts
        cli
idle:
        jmp     idle
.endproc

.proc irq
        pha
        bit     VIA_T1CL        ; reading T1C-L clears the T1 flag
        inc     VIA_ORB         ; count ticks on port B
        lda     #'*'
        sta     TEXT_OUT
        pla
        rti
.endproc

.segment "VECTORS"
        .word   start           ; NMI
        .word   start           ; RESET
        .word   irq             ; IRQ/BRK
