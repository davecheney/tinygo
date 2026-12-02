// Startup code for the Allwinner H3, called over FEL with "sunxi-fel exe".
//
// The boot ROM calls _start in SVC mode, on its own stack in SRAM A1, with the
// MMU on (sunxi-fel's translation table) and the D-cache off. _start saves the
// boot ROM context, switches to the program stack in DRAM and calls main.
// sunxi_return_to_fel restores that context and returns to the boot ROM, so
// the board is back in FEL mode when the program exits.

.section .start, "ax"
.arm
.global _start
.type   _start, %function
_start:
    // Save the boot ROM context on its own stack.
    mrs     r0, cpsr
    push    {r0, r4-r11, lr}
    ldr     r0, =sunxi_fel_sp
    str     sp, [r0]

    // Switch to the program stack.
    ldr     sp, =_stack_top

    // Enable VFP and NEON: full access to cp10 and cp11, then FPEXC.EN.
    mrc     p15, 0, r0, c1, c0, 2
    orr     r0, r0, #(0xf << 20)
    mcr     p15, 0, r0, c1, c0, 2
    isb
    mov     r0, #0x40000000
    vmsr    fpexc, r0

    // The SPL does not set CNTFRQ. The generic timer runs from the 24 MHz
    // oscillator.
    ldr     r0, =24000000
    mcr     p15, 0, r0, c14, c0, 0

    bl      main
    mov     r0, #0
    // Fall through to sunxi_return_to_fel.

.section .text.sunxi_return_to_fel
.global sunxi_return_to_fel
.type   sunxi_return_to_fel, %function
sunxi_return_to_fel:
    ldr     r1, =sunxi_fel_sp
    ldr     sp, [r1]
    pop     {r0, r4-r11, lr}
    msr     cpsr_c, r0
    bx      lr

.section .text.sunxi_read_cntpct
.global sunxi_read_cntpct
.type   sunxi_read_cntpct, %function
sunxi_read_cntpct:
    isb
    mrrc    p15, 0, r0, r1, c14
    bx      lr

// In .data, not .bss: preinit zeroes .bss after _start writes this word.
.section .data.sunxi_fel_sp
.align 2
sunxi_fel_sp:
    .word   0
