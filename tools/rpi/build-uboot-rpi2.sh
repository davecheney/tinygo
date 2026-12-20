#!/usr/bin/env bash
# Build U-Boot for the Raspberry Pi 2 Model B (BCM2836).
#
# Needs: arm-none-eabi-gcc arm-none-eabi-binutils dtc swig python-pyelftools
#   sudo pacman -S --needed arm-none-eabi-gcc arm-none-eabi-binutils dtc swig python-pyelftools
#
# Usage: UBOOT_DIR=~/devel/pi2-uboot build-uboot-rpi2.sh [git-ref]
# Output: $UBOOT_DIR/u-boot/u-boot.bin
set -euo pipefail

mkdir -p "${UBOOT_DIR:?set UBOOT_DIR to a work directory}"
cd "$UBOOT_DIR"

REF="${1:-}"
export CROSS_COMPILE=arm-none-eabi-

if [ ! -d u-boot ]; then
	git clone --depth 1 https://source.denx.de/u-boot/u-boot.git
fi

if [ -n "$REF" ]; then
	git -C u-boot fetch --depth 1 origin tag "$REF"
	git -C u-boot checkout "$REF"
fi

cd u-boot
make rpi_2_defconfig

# OpenSSL 4 removed the ENGINE API that the host signing tools use.
# The Pi does not need signed images, so build the host tools without libcrypto.
# TOOLS_KWBIMAGE selects TOOLS_LIBCRYPTO, so turn it off too.
scripts/config --disable TOOLS_KWBIMAGE --disable TOOLS_LIBCRYPTO

# The default pre-relocation malloc pool (0x400) is too small for the
# firmware's device tree ("alloc space exhausted ptr 418 limit 400").
scripts/config --set-val SYS_MALLOC_F_LEN 0x2000
make olddefconfig
grep -q '^CONFIG_SYS_MALLOC_F_LEN=0x2000$' .config

make -j4

echo
echo "Built: $(pwd)/u-boot.bin"
strings u-boot.bin | grep -m1 -o 'U-Boot 20[^(]*'
