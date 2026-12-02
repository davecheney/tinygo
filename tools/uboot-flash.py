#!/usr/bin/env python3
"""Write an ELF file to the SD card of a board that runs U-Boot, then boot it.

The board must have a USB serial adapter that resets the board when the host
sends a break, and a U-Boot environment like this:

    elffile=tinygo.elf
    bootcmd=fatload mmc 0:1 ${loadaddr} ${elffile} && setenv autostart yes && bootelf -s ${loadaddr}
    bootdelay=0

Usage: uboot-flash.py program.elf /dev/ttyACM0
"""

import os
import subprocess
import sys
import tempfile
import time

import serial

SOH, STX, EOT, ACK, NAK, CAN = 0x01, 0x02, 0x04, 0x06, 0x15, 0x18
PROMPT = b"U-Boot> "


def crc16(data):
    crc = 0
    for b in data:
        crc ^= b << 8
        for _ in range(8):
            crc = (crc << 1 ^ 0x1021) if crc & 0x8000 else crc << 1
            crc &= 0xFFFF
    return crc


def read_until(port, token, timeout):
    buf = b""
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        buf += port.read(4096)
        if token in buf:
            return buf
    raise TimeoutError(f"no {token!r} after {timeout}s, last output {buf[-200:]!r}")


def read_byte(port, timeout):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        b = port.read(1)
        if b:
            return b[0]
    raise TimeoutError("YMODEM: no reply from U-Boot")


def send_block(port, seq, payload):
    head = SOH if len(payload) == 128 else STX
    block = bytes([head, seq & 0xFF, 0xFF - (seq & 0xFF)]) + payload
    block += crc16(payload).to_bytes(2, "big")
    for _ in range(10):
        port.write(block)
        reply = read_byte(port, 10)
        if reply == ACK:
            return
        if reply == CAN:
            raise RuntimeError("YMODEM: U-Boot cancelled the transfer")
    raise RuntimeError(f"YMODEM: block {seq} not acknowledged")


def wait_for_c(port):
    while read_byte(port, 10) != ord("C"):
        pass


def ymodem_send(port, name, data):
    wait_for_c(port)
    header = name.encode() + b"\0" + str(len(data)).encode() + b"\0"
    send_block(port, 0, header.ljust(128, b"\0"))
    wait_for_c(port)
    for seq, off in enumerate(range(0, len(data), 1024), start=1):
        send_block(port, seq, data[off:off + 1024].ljust(1024, b"\x1a"))
    for _ in range(10):
        port.write(bytes([EOT]))
        if read_byte(port, 10) == ACK:
            break
    else:
        raise RuntimeError("YMODEM: EOT not acknowledged")
    # An empty header ends the batch.
    wait_for_c(port)
    send_block(port, 0, bytes(128))


def command(port, cmd, timeout=10):
    port.write(cmd.encode() + b"\r")
    out = read_until(port, PROMPT, timeout).decode("latin-1")
    return out.replace("\r", "")


def strip(elf):
    fd, path = tempfile.mkstemp(suffix=".elf")
    os.close(fd)
    subprocess.run(["llvm-objcopy", "--strip-all", elf, path], check=True)
    with open(path, "rb") as f:
        data = f.read()
    os.remove(path)
    return data


def main():
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    elf, device = sys.argv[1], sys.argv[2]
    data = strip(elf)

    port = serial.Serial(device, 115200, timeout=0.05)
    port.reset_input_buffer()
    port.send_break(0.1)
    # bootdelay is 0, so send carriage returns until U-Boot stops autoboot.
    buf = b""
    end = time.monotonic() + 20
    while PROMPT not in buf:
        if time.monotonic() > end:
            sys.exit(f"uboot-flash: no U-Boot prompt, last output {buf[-200:]!r}")
        buf += port.read(4096)
        if b"U-Boot 20" in buf:
            port.write(b"\r")
    time.sleep(0.2)
    port.reset_input_buffer()

    port.write(b"loady ${loadaddr}\r")
    ymodem_send(port, os.path.basename(elf), data)
    out = read_until(port, PROMPT, 10).decode("latin-1")
    if f"= {len(data)} Bytes" not in out:
        sys.exit(f"uboot-flash: loady failed: {out!r}")

    out = command(port, "fatwrite mmc 0:1 ${loadaddr} ${elffile} ${filesize}")
    if "bytes written" not in out:
        sys.exit(f"uboot-flash: fatwrite failed: {out}")
    command(port, "setenv verifyaddr 0x2000000")
    out = command(port, "fatload mmc 0:1 ${verifyaddr} ${elffile} && cmp.b ${loadaddr} ${verifyaddr} ${filesize}")
    if f"Total of {len(data)} byte(s) were the same" not in out:
        sys.exit(f"uboot-flash: verify failed: {out}")
    command(port, "setenv verifyaddr")

    port.write(b"run bootcmd\r")
    read_until(port, b"bytes read in", 10)
    port.close()
    print(f"uboot-flash: wrote and started {len(data)} bytes")


if __name__ == "__main__":
    main()
