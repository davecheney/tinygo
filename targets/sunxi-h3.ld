/* Allwinner H3, loaded over FEL into DRAM after the U-Boot SPL initialised it.
 * Section layout derived from sunxi-tools bare-metal.lds: the .start section
 * contains the entry point and must be first in the image, because FEL calls
 * the load address.
 */

OUTPUT_ARCH(arm)
ENTRY(_start)

MEMORY {
    dram : ORIGIN = 0x40000000, LENGTH = 512M
}

__stack_size = 64K;
__heap_size = 64M;

SECTIONS
{
    .text :
    {
        KEEP(*(.start))
        *(.text)
        *(.text.*)
        . = ALIGN(4);
    } >dram

    .rodata :
    {
        . = ALIGN(4);
        *(.rodata)
        *(.rodata.*)
        . = ALIGN(4);
    } >dram

    /* FEL writes the image directly into DRAM, so .data needs no copy. */
    .data :
    {
        . = ALIGN(4);
        _sdata = .;
        *(.data)
        *(.data.*)
        . = ALIGN(4);
        _edata = .;
    } >dram

    .bss (NOLOAD) :
    {
        . = ALIGN(4);
        _sbss = .;
        *(.bss)
        *(.bss.*)
        *(COMMON)
        . = ALIGN(4);
        _ebss = .;
    } >dram

    .stack (NOLOAD) :
    {
        . = ALIGN(16);
        . += __stack_size;
        _stack_top = .;
    } >dram

    /DISCARD/ :
    {
        *(.dynstr*)
        *(.dynamic*)
        *(.plt*)
        *(.interp*)
        *(.gnu*)
        *(.note*)
        *(.ARM.exidx)
        *(.ARM.exidx.*)
    }
}

/* For the memory allocator. */
_heap_start = ALIGN(_stack_top, 16);
_heap_end = _heap_start + __heap_size;
_globals_start = _sdata;
_globals_end = _ebss;
