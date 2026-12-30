// Boot block, start code and exception vectors for the Macintosh Plus, SE and
// Classic.

// The ROM reads the first two sectors of the disk and calls offset 2 when the
// high byte of the version is 0x44 (Inside Macintosh volume IV and V, "Boot
// Blocks"). The code can not depend on its own address.
.section .boot,"ax",@progbits
.global tinygo_boot
tinygo_boot:
    .ascii  "LK"
    .short  0x6000, 0x0086              // bra.w to offset 0x8a
    .short  0x4418                      // version
    .short  0                           // page flags
    .byte   6
    .ascii  "System         "
    .byte   6
    .ascii  "Finder         "
    .byte   7
    .ascii  "MacsBug        "
    .byte   12
    .ascii  "Disassembler   "
    .byte   13
    .ascii  "StartUpScreen  "
    .byte   6
    .ascii  "Finder         "
    .byte   9
    .ascii  "Clipboard      "
    .short  10                          // open files
    .short  20                          // event queue size
    .long   0x4300, 0x8000, 0x20000     // system heap sizes

    // The program must fit below the stack of the ROM.
    move.l  0x108, %d0                  // MemTop
    lsr.l   #1, %d0
    sub.l   #0x10000, %d0
    cmpi.l  #_load_end, %d0
    bcs     .Lboot_fail

    moveq   #3, %d7
.Lboot_retry:
    lea     (.Lboot_pb,%pc), %a0
    move.w  0x210, %d0                  // BootDrive
    move.w  %d0, (22,%a0)               // ioVRefNum
    move.w  0xb34, %d0                  // BtDskRfn
    move.w  %d0, (24,%a0)               // ioRefNum
    move.l  #_load_start, %d0
    move.l  %d0, (32,%a0)               // ioBuffer
    move.l  #_load_size, %d0
    move.l  %d0, (36,%a0)               // ioReqCount
    move.w  #1, %d0
    move.w  %d0, (44,%a0)               // ioPosMode, from the start of the disk
    move.l  #0x800, %d0
    move.l  %d0, (46,%a0)               // ioPosOffset, see builder/macfloppy.go
    .short  0xa002                      // _Read
    cmpi.w  #0, %d0
    beq     .Lboot_ok
    sub.l   #1, %d7
    bne     .Lboot_retry

.Lboot_fail:
    // Draw a black bar on the screen and stop.
    move.l  0x824, %a0                  // ScrnBase
    move.l  #256, %d1
    moveq   #-1, %d0
.Lboot_bar:
    move.l  %d0, (%a0)+
    sub.l   #1, %d1
    bne     .Lboot_bar
.Lboot_stop:
    bra     .Lboot_stop

.Lboot_ok:
    jmp     _start

    .balign 2
.Lboot_pb:
    .space  50

.section .init,"ax",@progbits
.global _start
.type _start,@function
_start:
#ifndef MAC_TOOLBOX
    .short  0x46fc, 0x2700              // move.w #0x2700, %sr
#endif
    lea     _stack_top, %sp
    lea     _sbss, %a0
    move.l  #_ebss, %d1
    moveq   #0, %d0
.Lclear:
    move.l  %d0, (%a0)+
    move.l  %a0, %d2
    cmp.l   %d1, %d2
    bne     .Lclear
    jsr     main

.section .text.tinygo_interrupt1,"ax",@progbits
.global tinygo_interrupt1
tinygo_interrupt1:
    movem.l %d0-%d1/%a0-%a1, -(%sp)
    jsr     tinygo_handleVIA
    movem.l (%sp)+, %d0-%d1/%a0-%a1
.global tinygo_interruptIgnore
tinygo_interruptIgnore:
    .short  0x4e73                      // rte

// One stub for each exception vector from 2 to 11.
.section .text.tinygo_exceptions,"ax",@progbits
.global tinygo_exceptions
tinygo_exceptions:
.irp vector, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11
    .short  0x2f3c, 0, \vector          // move.l #vector, -(%sp)
    .short  0x6000, (9 - (\vector - 2)) * 10 + 2  // bra.w .Lexception
.endr
.Lexception:
    move.l  %sp, %a0
    move.l  %a0, -(%sp)
    jsr     tinygo_handleException
.Lexception_stop:
    bra     .Lexception_stop
