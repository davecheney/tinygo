.section .text.tinygo_scanCurrentStack,"ax",@progbits
.global tinygo_scanCurrentStack
.type tinygo_scanCurrentStack,@function
tinygo_scanCurrentStack:
    // Push the callee-saved registers, so that the scan finds pointers in them.
    movem.l %d2-%d7/%a2-%a6, -(%sp)
    move.l  %sp, %a0
    move.l  %a0, -(%sp)
    jsr     tinygo_scanstack
    lea     (48,%sp), %sp
    rts

.section .text.tinygo_longjmp,"ax",@progbits
.global tinygo_longjmp
.type tinygo_longjmp,@function
tinygo_longjmp:
    move.l  (4,%sp), %a0
    move.l  (8,%a0), %a6                // the frame pointer
    move.l  (4,%a0), %a1                // jumpPC
    move.l  (%a0), %sp                  // jumpSP
    moveq   #1, %d0
    jmp     (%a1)

// The 68000 multiplies 16 bits, and compiler-rt has no 32-bit multiplication.
// LLVM can not assemble mulu.w with a memory operand.
// uint32_t __mulsi3(uint32_t a, uint32_t b)
.section .text.__mulsi3,"ax",@progbits
.global __mulsi3
.type __mulsi3,@function
__mulsi3:
    move.w  (4,%sp), %d0                // high half of a
    .short  0xc0ef, 10                  // mulu.w (10,%sp), %d0, low half of b
    move.w  (6,%sp), %d1                // low half of a
    .short  0xc2ef, 8                   // mulu.w (8,%sp), %d1, high half of b
    add.w   %d1, %d0
    swap    %d0
    clr.w   %d0
    move.w  (6,%sp), %d1
    .short  0xc2ef, 10                  // mulu.w (10,%sp), %d1
    add.l   %d1, %d0
    rts

// picolibc has only byte loops for these functions, which take 60 cycles for
// each byte.

// void *memset(void *dst, int c, size_t n)
.section .text.memset,"ax",@progbits
.global memset
.type memset,@function
memset:
    move.l  (4,%sp), %a0
    move.l  (8,%sp), %d0
    move.l  (12,%sp), %d1
    cmpi.l  #16, %d1
    bcs     .Lset_bytes

    // Copy the byte to all four bytes of d0.
    move.l  %d2, -(%sp)
    and.l   #0xff, %d0
    move.l  %d0, %d2
    lsl.l   #8, %d2
    or.l    %d2, %d0
    move.l  %d0, %d2
    swap    %d2
    or.l    %d2, %d0

    move.l  %a0, %d2
    btst    #0, %d2
    beq     .Lset_aligned
    move.b  %d0, (%a0)+
    sub.l   #1, %d1
.Lset_aligned:
    move.l  %d1, %d2
    lsr.l   #5, %d2
    beq     .Lset_longs
.Lset_loop32:
    move.l  %d0, (%a0)+
    move.l  %d0, (%a0)+
    move.l  %d0, (%a0)+
    move.l  %d0, (%a0)+
    move.l  %d0, (%a0)+
    move.l  %d0, (%a0)+
    move.l  %d0, (%a0)+
    move.l  %d0, (%a0)+
    sub.l   #1, %d2
    bne     .Lset_loop32
.Lset_longs:
    move.l  %d1, %d2
    and.l   #0x1c, %d2
    beq     .Lset_rest
.Lset_loop4:
    move.l  %d0, (%a0)+
    sub.l   #4, %d2
    bne     .Lset_loop4
.Lset_rest:
    and.l   #3, %d1
    move.l  (%sp)+, %d2

.Lset_bytes:
    cmpi.l  #0, %d1
    beq     .Lset_done
.Lset_loop1:
    move.b  %d0, (%a0)+
    sub.l   #1, %d1
    bne     .Lset_loop1
.Lset_done:
    move.l  (4,%sp), %a0
    move.l  %a0, %d0
    rts

// void *memmove(void *dst, const void *src, size_t n)
.section .text.memmove,"ax",@progbits
.global memmove
.type memmove,@function
.global memcpy
.type memcpy,@function
memmove:
memcpy:
    move.l  %d2, -(%sp)
    move.l  (8,%sp), %a0
    move.l  (12,%sp), %a1
    move.l  (16,%sp), %d1

    // Copy from the end if dst - src, as an unsigned number, is below n.
    move.l  %a0, %d0
    move.l  %a1, %d2
    sub.l   %d2, %d0
    cmp.l   %d1, %d0
    bcs     .Lmove_backward

    cmpi.l  #16, %d1
    bcs     .Lmove_bytes
    btst    #0, %d0                     // one address is odd, one is even
    bne     .Lmove_bytes
    btst    #0, %d2
    beq     .Lmove_aligned
    move.b  (%a1)+, (%a0)+
    sub.l   #1, %d1
.Lmove_aligned:
    move.l  %d1, %d2
    lsr.l   #5, %d2
    beq     .Lmove_longs
.Lmove_loop32:
    move.l  (%a1)+, (%a0)+
    move.l  (%a1)+, (%a0)+
    move.l  (%a1)+, (%a0)+
    move.l  (%a1)+, (%a0)+
    move.l  (%a1)+, (%a0)+
    move.l  (%a1)+, (%a0)+
    move.l  (%a1)+, (%a0)+
    move.l  (%a1)+, (%a0)+
    sub.l   #1, %d2
    bne     .Lmove_loop32
.Lmove_longs:
    move.l  %d1, %d2
    and.l   #0x1c, %d2
    beq     .Lmove_rest
.Lmove_loop4:
    move.l  (%a1)+, (%a0)+
    sub.l   #4, %d2
    bne     .Lmove_loop4
.Lmove_rest:
    and.l   #3, %d1
.Lmove_bytes:
    cmpi.l  #0, %d1
    beq     .Lmove_done
.Lmove_loop1:
    move.b  (%a1)+, (%a0)+
    sub.l   #1, %d1
    bne     .Lmove_loop1
.Lmove_done:
    move.l  (%sp)+, %d2
    move.l  (4,%sp), %a0
    move.l  %a0, %d0
    rts

.Lmove_backward:
    adda.l  %d1, %a0
    adda.l  %d1, %a1
    cmpi.l  #16, %d1
    bcs     .Lback_bytes
    btst    #0, %d0
    bne     .Lback_bytes
    move.l  %a1, %d2
    btst    #0, %d2
    beq     .Lback_aligned
    move.b  -(%a1), -(%a0)
    sub.l   #1, %d1
.Lback_aligned:
    move.l  %d1, %d2
    lsr.l   #2, %d2
.Lback_loop4:
    move.l  -(%a1), -(%a0)
    sub.l   #1, %d2
    bne     .Lback_loop4
    and.l   #3, %d1
.Lback_bytes:
    cmpi.l  #0, %d1
    beq     .Lmove_done
.Lback_loop1:
    move.b  -(%a1), -(%a0)
    sub.l   #1, %d1
    bne     .Lback_loop1
    bra     .Lmove_done
