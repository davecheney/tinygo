/* The boot block loads the program at 0x40000. That is above the system heap of
 * the ROM, and below its stack at half of the memory. The runtime sets the end
 * of the heap to the start of the screen. */
MEMORY
{
    BOOT (rx) : ORIGIN = 0x0003fc00, LENGTH = 1K
    RAM (rwx) : ORIGIN = 0x00040000, LENGTH = 3816K
}

_stack_size = 8K;

SECTIONS
{
    .boot :
    {
        KEEP(*(.boot))
        . = ORIGIN(BOOT) + LENGTH(BOOT);
    } >BOOT :ram
}

INCLUDE "targets/m68k.ld"

_load_size = (_load_end - _load_start + 511) / 512 * 512;
_heap_start = ALIGN(_ebss, 16);
_heap_end = ORIGIN(RAM) + LENGTH(RAM);
