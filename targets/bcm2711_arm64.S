// AArch64 startup code for the BCM2711, called by the U-Boot bootelf command.
//
// bootelf calls _start as a function at EL2, with the MMU and caches on and the
// console UART configured. _start saves the U-Boot context, switches to the
// program stack and calls main. bcm283x_return_to_uboot returns to U-Boot.

.section .start, "ax"
.global _start
.type   _start, %function
_start:
    // Drop the instructions of the previous program.
    ic      iallu
    dsb     sy
    isb

    // Save the U-Boot context on its own stack. x18 holds U-Boot data.
    stp     x18, x19, [sp, #-112]!
    stp     x20, x21, [sp, #16]
    stp     x22, x23, [sp, #32]
    stp     x24, x25, [sp, #48]
    stp     x26, x27, [sp, #64]
    stp     x28, x29, [sp, #80]
    mrs     x1, daif
    stp     x30, x1, [sp, #96]
    ldr     x0, =bcm2711_uboot_sp
    mov     x1, sp
    str     x1, [x0]

    ldr     x0, =_stack_top
    mov     sp, x0

    // Do not trap FP and SIMD. See CPTR_EL2 in the Armv8-A ARM.
    mov     x0, #0x33ff
    msr     cptr_el2, x0
    isb

    bl      main
    mov     x0, #0
    b       bcm283x_return_to_uboot

.section .text.bcm283x_return_to_uboot, "ax"
.global bcm283x_return_to_uboot
.type   bcm283x_return_to_uboot, %function
bcm283x_return_to_uboot:
    ldr     x1, =bcm2711_uboot_sp
    ldr     x1, [x1]
    mov     sp, x1
    ldp     x30, x1, [sp, #96]
    msr     daif, x1
    ldp     x28, x29, [sp, #80]
    ldp     x26, x27, [sp, #64]
    ldp     x24, x25, [sp, #48]
    ldp     x22, x23, [sp, #32]
    ldp     x20, x21, [sp, #16]
    ldp     x18, x19, [sp], #112
    ret

// In .data, not .bss: preinit zeroes .bss after _start writes this word.
.section .data.bcm2711_uboot_sp, "aw"
.balign 8
bcm2711_uboot_sp:
    .quad   0

// Start cores 1 to 3 with the MMU settings of core 0.
.section .text.bcm2711_start_cores, "ax"
.global bcm2711_start_cores
.type   bcm2711_start_cores, %function
bcm2711_start_cores:
    // The other cores read core_config with their caches off, so clean it.
    ldr     x0, =core_config
    mrs     x1, ttbr0_el2
    mrs     x2, mair_el2
    stp     x1, x2, [x0]
    mrs     x1, tcr_el2
    mrs     x2, vbar_el2
    stp     x1, x2, [x0, #16]
    mrs     x1, sctlr_el2
    str     x1, [x0, #32]
    dc      civac, x0

    // The firmware parks each core until its spin table entry is not zero.
    // spin_cpu1 to spin_cpu3 in armstub8.S of github.com/raspberrypi/tools.
    mov     x0, #0xe0
    ldr     x1, =core_start
    stp     x1, x1, [x0]
    str     x1, [x0, #16]
    dc      civac, x0
    add     x0, x0, #16
    dc      civac, x0
    dsb     sy
    sev
    ret

.section .text.core_start, "ax"
.type   core_start, %function
core_start:
    // System stacks grow down from _stack_top, _stack_top + __stack_size, etc.
    mrs     x0, mpidr_el1
    and     x0, x0, #3
    ldr     x1, =__stack_size
    ldr     x2, =_stack_top
    madd    x0, x0, x1, x2
    mov     sp, x0

    ldr     x0, =core_config
    ldp     x1, x2, [x0]
    msr     ttbr0_el2, x1
    msr     mair_el2, x2
    ldp     x1, x2, [x0, #16]
    msr     tcr_el2, x1
    msr     vbar_el2, x2
    ldr     x1, [x0, #32]
    mov     x2, #0x33ff
    msr     cptr_el2, x2
    isb
    tlbi    alle2
    ic      iallu
    dsb     sy
    isb
    msr     sctlr_el2, x1               // enables the MMU and caches
    isb

    b       tinygo_runSecondaryCore

// In its own cache line.
.section .data.core_config, "aw"
.balign 64
core_config:
    .space  64
