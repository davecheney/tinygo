// Startup code for the BCM2835, called by the U-Boot bootelf command.
//
// bootelf calls _start as a function, in SVC mode, with the mini UART already
// configured. _start saves the U-Boot context, switches to the program stack
// and calls main. bcm2835_return_to_uboot restores that context and returns
// to U-Boot.

.section .start, "ax"
.arm
.global _start
.type   _start, %function
_start:
    // Save the U-Boot context on its own stack.
    mrs     r0, cpsr
    push    {r0, r4-r11, lr}
    ldr     r0, =bcm2835_uboot_sp
    str     sp, [r0]

    // Switch to the program stack.
    ldr     sp, =_stack_top

    // Enable VFP: full access to cp10 and cp11, then FPEXC.EN.
    // ARM1176JZF-S TRM 3.2.27 (CPACR), and 3.2.22 for the prefetch flush.
    mrc     p15, 0, r0, c1, c0, 2
    orr     r0, r0, #(0xf << 20)
    mcr     p15, 0, r0, c1, c0, 2
    mov     r0, #0
    mcr     p15, 0, r0, c7, c5, 4
    mov     r0, #0x40000000
    vmsr    fpexc, r0

    bl      main
    mov     r0, #0
    // Fall through to bcm2835_return_to_uboot.

.section .text.bcm2835_return_to_uboot
.global bcm2835_return_to_uboot
.type   bcm2835_return_to_uboot, %function
bcm2835_return_to_uboot:
    ldr     r1, =bcm2835_uboot_sp
    ldr     sp, [r1]
    pop     {r0, r4-r11, lr}
    msr     cpsr_c, r0
    bx      lr

// In .data, not .bss: preinit zeroes .bss after _start writes this word.
.section .data.bcm2835_uboot_sp
.align 2
bcm2835_uboot_sp:
    .word   0
