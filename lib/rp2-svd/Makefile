SVDTOOLS ?= svdtools

# pico-sdk 2.3.1
PICO_SDK = 079c6f39023649b154152db30f1d781e884879bc

all: svd/rp2040.svd svd/rp2350.svd

svd/%.svd: tinygo/%.yaml pico-sdk/%.svd
	$(SVDTOOLS) patch $< $@

pico-sdk/rp2040.svd: CHIP = RP2040
pico-sdk/rp2350.svd: CHIP = RP2350
pico-sdk/%.svd:
	mkdir -p $(@D)
	curl -fsSL -o $@ https://raw.githubusercontent.com/raspberrypi/pico-sdk/$(PICO_SDK)/src/$*/hardware_regs/$(CHIP).svd

.PHONY: all
.SECONDARY: pico-sdk/rp2040.svd pico-sdk/rp2350.svd
