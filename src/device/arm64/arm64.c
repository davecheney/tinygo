#include <stdint.h>

// The DAIF I bit masks IRQs. See DAIF in the Armv8-A ARM.
void tinygo_arm64_enable_interrupts(uintptr_t mask) {
    if ((mask & (1 << 7)) == 0) {
        asm volatile("msr daifclr, #2" ::: "memory");
    }
}

uintptr_t tinygo_arm64_disable_interrupts(void) {
    uintptr_t mask;
    asm volatile(
        "mrs %0, daif\n\t"
        "msr daifset, #2"
        : "=r"(mask)
        :
        : "memory"
    );
    return mask;
}

void tinygo_arm64_dsb(void) {
    asm volatile("dsb sy" ::: "memory");
}

void tinygo_arm64_sev(void) {
    asm volatile("sev" ::: "memory");
}

void tinygo_arm64_wfe(void) {
    asm volatile("wfe" ::: "memory");
}

void tinygo_arm64_yield(void) {
    asm volatile("yield" ::: "memory");
}

uintptr_t tinygo_arm64_get_mpidr(void) {
    uintptr_t result;
    asm volatile("mrs %0, mpidr_el1" : "=r"(result));
    return result;
}

// CTR_EL0.DminLine is the log2 of the number of words in the smallest line.
static uintptr_t dcache_line(void) {
    uintptr_t ctr;
    asm volatile("mrs %0, ctr_el0" : "=r"(ctr));
    return (uintptr_t)4 << ((ctr >> 16) & 0xf);
}

void tinygo_arm64_clean_dcache(uintptr_t addr, uintptr_t size) {
    uintptr_t line = dcache_line();
    for (uintptr_t a = addr & ~(line - 1); a < addr + size; a += line) {
        asm volatile("dc cvac, %0" :: "r"(a) : "memory");
    }
    tinygo_arm64_dsb();
}

void tinygo_arm64_invalidate_dcache(uintptr_t addr, uintptr_t size) {
    uintptr_t line = dcache_line();
    for (uintptr_t a = addr & ~(line - 1); a < addr + size; a += line) {
        asm volatile("dc ivac, %0" :: "r"(a) : "memory");
    }
    tinygo_arm64_dsb();
}
