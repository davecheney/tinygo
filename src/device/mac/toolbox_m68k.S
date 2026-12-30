// Calls to the Macintosh Toolbox and the operating system.

// The globals of QuickDraw are below A5, and the application parameters above.
.section .bss.tinygo_macA5,"aw",@nobits
.balign 4
    .space  256
.global tinygo_macA5
tinygo_macA5:
    .space  64

// The disk cache of the File Manager has its return addresses on a stack in a6.
.section .bss.tinygo_macA6,"aw",@nobits
.balign 4
    .space  1024
tinygo_macA6:
    .space  4

// void tinygo_macToolbox(uint32_t trap, const uint16_t *args, uint32_t argWords,
//                        uint16_t *result, uint32_t resultWords)
// See Inside Macintosh volume I, chapter 4 "Using Assembly Language".
.section .text.tinygo_macToolbox,"ax",@progbits
.global tinygo_macToolbox
.type tinygo_macToolbox,@function
tinygo_macToolbox:
    // The Toolbox changes d2, which the C calling convention preserves.
    movem.l %d2-%d7/%a2-%a6, -(%sp)
    move.l  (48,%sp), %d0
    move.l  (52,%sp), %a0
    move.l  (56,%sp), %d1
    move.l  (60,%sp), %a3
    move.l  (64,%sp), %d3

    // Execute the trap from the stack. Bit 10 makes it return to the caller of
    // the trap, so that the arguments are at the correct place.
    or.l    #0x400, %d0
    move.w  %d0, -(%sp)
    move.l  %sp, %a2

    moveq   #0, %d0
    move.l  %d3, %d2
    beq     .Largs
.Lspace:
    move.w  %d0, -(%sp)
    sub.l   #1, %d2
    bne     .Lspace
.Largs:
    move.l  %d1, %d2
    beq     .Lcall
    adda.l  %d1, %a0
    adda.l  %d1, %a0
.Larg:
    move.w  -(%a0), -(%sp)
    sub.l   #1, %d2
    bne     .Larg
.Lcall:
    lea     tinygo_macA5, %a5
    lea     tinygo_macA6, %a6
    jsr     (%a2)

    move.l  %d3, %d2
    beq     .Ldone
.Lresult:
    move.w  (%sp)+, (%a3)+
    sub.l   #1, %d2
    bne     .Lresult
.Ldone:
    lea     (2,%a2), %sp
    movem.l (%sp)+, %d2-%d7/%a2-%a6
    rts

// uint32_t tinygo_macOS(uint32_t trap, uint32_t d0, uintptr_t a0)
.section .text.tinygo_macOS,"ax",@progbits
.global tinygo_macOS
.type tinygo_macOS,@function
tinygo_macOS:
    movem.l %d2-%d7/%a2-%a6, -(%sp)
    move.l  (48,%sp), %d1
    move.l  (52,%sp), %d0
    move.l  (56,%sp), %a0
    .short  0x3f3c, 0x4e75              // move.w #0x4e75, -(%sp), rts
    move.w  %d1, -(%sp)
    move.l  %sp, %a2
    lea     tinygo_macA5, %a5
    lea     tinygo_macA6, %a6
    jsr     (%a2)
    lea     (4,%a2), %sp
    movem.l (%sp)+, %d2-%d7/%a2-%a6
    rts

// The ROM calls this instead of SysError, with the error in d0.
.section .text.tinygo_macSysError,"ax",@progbits
.global tinygo_macSysError
.type tinygo_macSysError,@function
tinygo_macSysError:
    move.l  (%sp), %a0
    move.l  %a0, -(%sp)
    move.l  %d0, -(%sp)
    jsr     tinygo_handleSysError
.Lstop:
    bra     .Lstop
