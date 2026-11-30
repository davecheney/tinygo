//go:build esp32c6

package machine

import (
	"device/esp"
	"runtime/volatile"
	"unsafe"
)

// InitADC initialises the APB_SARADC and Modem/ADC peripheral on ESP32-C6.
// On C6 the clock/reset gating moved to PCR (not SYSTEM as on C3), and the
// SARADC CLKM divider configuration also lives in PCR.
func InitADC() {
	esp.PCR.SetSARADC_CONF_SARADC_CLK_EN(1)

	// Reset and enable the SARADC bus clock via PCR.
	esp.PCR.SetSARADC_CONF_SARADC_REG_CLK_EN(1)
	esp.PCR.SetSARADC_CONF_SARADC_RST_EN(1)
	esp.PCR.SetSARADC_CONF_SARADC_RST_EN(0)
	esp.PCR.SetSARADC_CONF_SARADC_REG_RST_EN(1)
	esp.PCR.SetSARADC_CONF_SARADC_REG_RST_EN(0)

	modemClockModuleEnableForADC()

	// Enable REG_I2C: Enter regi2c reset mode
	esp.PMU.SetRF_PWC_PERIF_I2C_RSTB(0)
	// Enable REGI2C for SAR_ADC and TSENS
	esp.PMU.SetRF_PWC_XPD_PERIF_I2C(1)
	// Release regi2c reset mode, enter work mode
	esp.PMU.SetRF_PWC_PERIF_I2C_RSTB(1)

	// Select clock source 1 (PLL_F80M)
	esp.PCR.SetSARADC_CLKM_CONF_SARADC_CLKM_SEL(1)
	// At boot we have the CLKM values (4, 0, 0) but in ADC one-shot mode
	// the CLKM values are changed to (15, 1, 0) (source: esp-idf hal/adc_oneshot_hal.c)
	esp.PCR.SetSARADC_CLKM_CONF_SARADC_CLKM_DIV_NUM(15) // see ADC_LL_CLKM_DIV_NUM_DEFAULT hal/esp32c6/include/hal/adc_ll.h
	esp.PCR.SetSARADC_CLKM_CONF_SARADC_CLKM_DIV_B(1)
	esp.PCR.SetSARADC_CLKM_CONF_SARADC_CLKM_DIV_A(0)
	esp.PCR.SetSARADC_CLKM_CONF_SARADC_CLKM_EN(1)

	// Power up the SAR ADC in software  mode (3), no FSM config needed, FSM_REG defaults to 0x00FF0808
	esp.APB_SARADC.SetCTRL_XPD_SAR_FORCE(3)
	esp.APB_SARADC.SetCTRL_SAR_CLK_GATED(1)
	esp.APB_SARADC.SetCTRL_SAR_CLK_DIV(1)

	adcSelfCalibrate()
}

const (
	adcUnits    = 1
	adcCalMagic = uint32(0xADC1C601)
)

// adcChannel maps GPIO0 to GPIO6 to ADC1 channels 0 to 6. The ESP32-C6 has no ADC2.
func adcChannel(p Pin) (unit, ch uint32, ok bool) {
	switch {
	case p <= 6:
		return 0, uint32(p), true
	default:
		return 0, 0, false
	}
}

// adcCalRegs returns the LP_AON scratch registers that retain the ADC calibration code across resets.
func adcCalRegs() (magic, code *volatile.Register32) {
	return &esp.LP_AON.STORE0, &esp.LP_AON.STORE1
}

// LP_I2C_ANA_MST I2C0_CTRL bit-field shifts.
const (
	c6SlaveIDShift = 0  // bits [7:0]
	c6AddrShift    = 8  // bits [15:8]
	c6DataShift    = 16 // bits [23:16]
	c6WrCntlShift  = 24 // bit [24]
	c6BusyBit      = uint32(1 << 25)

	// c6SarI2CDeviceEn is BIT(7) in LP_I2C_ANA_MST.DEVICE_EN for I2C_SAR_ADC (0x69).
	c6SarI2CDeviceEn = uint32(1 << 7)
)

// ANA_CONFIG / ANA_CONFIG2 register addresses and bits for the internal SAR I2C
// domain on ESP32-C6. These differ from C3's SENS block (0x6000_E044/048).
// Source: soc/esp32c6/include/soc/regi2c_defs.h
const (
	c6AnaConfigReg  = uintptr(0x600AF81C) // clear ANA_I2C_SAR_FORCE_PD (bit 18)
	c6AnaConfig2Reg = uintptr(0x600AF820) // set   ANA_I2C_SAR_FORCE_PU  (bit 16)
	c6SarForcePD    = uint32(1 << 18)
	c6SarForcePU    = uint32(1 << 16)
)

// sarEnable powers up the internal SAR I2C domain and enables the LP_I2C_ANA_MST
// clock and SAR slave device before any regI2C access.
// Matches regi2c_ctrl_ll_i2c_saradc_enable() + regi2c_enable_block(REGI2C_SAR_I2C).
func (r regI2C) sarEnable() {
	cfg := (*volatile.Register32)(unsafe.Pointer(c6AnaConfigReg))
	cfg2 := (*volatile.Register32)(unsafe.Pointer(c6AnaConfig2Reg))
	cfg.Set(cfg.Get() &^ c6SarForcePD)
	cfg2.Set(cfg2.Get() | c6SarForcePU)

	// Enable the LP_I2C_ANA_MST master clock (MODEM_LPCON.CLK_CONF bit 2).
	esp.MODEM_LPCON.SetCLK_CONF_CLK_I2C_MST_EN(1)
	// Enable the master's own clock gate (LP_I2C_ANA_MST.DATE bit 28).
	esp.LP_I2C_ANA_MST.SetDATE_I2C_MAT_CLK_EN(1)
	// Enable the SAR ADC slave device (DEVICE_EN bit 7).
	dev := esp.LP_I2C_ANA_MST.GetDEVICE_EN_LP_I2C_ANA_MAST_I2C_DEVICE_EN()
	esp.LP_I2C_ANA_MST.SetDEVICE_EN_LP_I2C_ANA_MAST_I2C_DEVICE_EN(dev | c6SarI2CDeviceEn)
}

// writeMask implements the REGI2C_WRITE_MASK macro for ESP32-C6 via LP_I2C_ANA_MST.
// It reads the current byte at regAddr, updates the [msb:lsb] bitfield, and writes
// it back. Matches esp_rom_regi2c_write_mask() in esp_rom_regi2c_esp32c6.c.
func (r regI2C) writeMask(regAddr, msb, lsb, data uint8) {
	ctrl := &esp.LP_I2C_ANA_MST.I2C0_CTRL
	rdata := &esp.LP_I2C_ANA_MST.I2C0_DATA

	// Issue a read command: slave_id | (reg_addr << 8), no WR_CNTL bit.
	readCmd := (uint32(i2cSarADC) << c6SlaveIDShift) | (uint32(regAddr) << c6AddrShift)
	volatile.StoreUint32(&ctrl.Reg, readCmd)
	for volatile.LoadUint32(&ctrl.Reg)&c6BusyBit != 0 {
	}
	cur := volatile.LoadUint32(&rdata.Reg) & 0xFF

	// Modify the [msb:lsb] bitfield.
	mask := uint32(1<<(msb-lsb+1)-1) << lsb
	cur &^= mask
	cur |= uint32(data&(1<<(msb-lsb+1)-1)) << lsb

	// Issue a write command: slave_id | (reg_addr<<8) | WR_CNTL | (data<<16).
	writeCmd := (uint32(i2cSarADC) << c6SlaveIDShift) |
		(uint32(regAddr) << c6AddrShift) |
		(uint32(1) << c6WrCntlShift) |
		((cur & 0xFF) << c6DataShift)
	volatile.StoreUint32(&ctrl.Reg, writeCmd)
	for volatile.LoadUint32(&ctrl.Reg)&c6BusyBit != 0 {
	}
}

// Enables the modem FE clock for the ADC.
// Ported from s_sar_power_acquire() in esp_hw_support/port/esp32c6/sar_periph_ctrl.c.
func modemClockModuleEnableForADC() {
	initModemClocks()

	// Enable Modem Clk - ADC ( => see modem_clock_device_enable(ctx, 1))
	esp.MODEM_SYSCON.SetCLK_CONF1_CLK_FE_APB_EN(1)
	esp.MODEM_SYSCON.SetCLK_CONF1_CLK_FE_80M_EN(1)
}

type c6ModemClockDomain int

const (
	modemClockDomainModemAPB c6ModemClockDomain = iota // see hal/include/hal/modem_clock_types.h
	modemClockDomainModemPeriph
	modemClockDomainWiFi
	modemClockDomainBT
	modemClockDomainModemFE
	modemClockDomainIEEE802154
	modemClockDomainLPAPB
	modemClockDomainI2CMaster
	modemClockDomainCoex
	modemClockDomainWiFiPwr
	modemClockDomainMax
)

const (
	pmuHpIcgModemCodeSleep  = 0 // see esp_hw_support/include/esp_private/esp_pmu.h
	pmuHpIcgModemCodeModem  = 1
	pmuHpIcgModemCodeActive = 2
)

// The ICG code's bit 0, 1 and 2 indicates the ICG state
// of pmu SLEEP, MODEM and ACTIVE mode respectively
const (
	icgNogatingActive = 1 << pmuHpIcgModemCodeActive // see esp_hw_support/modem_clock.c
	icgNogatingSleep  = 1 << pmuHpIcgModemCodeSleep
	icgNogatingModem  = 1 << pmuHpIcgModemCodeModem
)

// Sets the default modem ICG bitmaps.
// Ported from modem_clock_module_icg_map_init_all() in esp_hw_support/modem_clock.c.
func initModemClocks() {
	for domain := modemClockDomainModemAPB; domain < modemClockDomainMax; domain++ {
		bitmap := getInitialGatingMode(domain)
		modemClockSetClockDomainICGBitmap(domain, bitmap)
	}
}

// Ported from initial_gating_mode in esp_hw_support/modem_clock.c.
func getInitialGatingMode(domain c6ModemClockDomain) uint32 {
	switch domain {
	case modemClockDomainModemAPB:
		return esp.MODEM_SYSCON.GetCLK_CONF_POWER_ST_CLK_MODEM_APB_ST_MAP() | icgNogatingActive | icgNogatingModem
	case modemClockDomainModemPeriph:
		return esp.MODEM_SYSCON.GetCLK_CONF_POWER_ST_CLK_MODEM_PERI_ST_MAP() | icgNogatingActive
	case modemClockDomainWiFi:
		return esp.MODEM_SYSCON.GetCLK_CONF_POWER_ST_CLK_WIFI_ST_MAP() | icgNogatingActive | icgNogatingModem
	case modemClockDomainBT:
		return esp.MODEM_SYSCON.GetCLK_CONF_POWER_ST_CLK_BT_ST_MAP() | icgNogatingActive
	case modemClockDomainModemFE:
		return esp.MODEM_SYSCON.GetCLK_CONF_POWER_ST_CLK_FE_ST_MAP() | icgNogatingActive | icgNogatingModem
	case modemClockDomainIEEE802154:
		return esp.MODEM_SYSCON.GetCLK_CONF_POWER_ST_CLK_ZB_ST_MAP() | icgNogatingActive
	case modemClockDomainLPAPB:
		return esp.MODEM_LPCON.GetCLK_CONF_POWER_ST_CLK_LP_APB_ST_MAP() | icgNogatingActive | icgNogatingModem
	case modemClockDomainI2CMaster:
		return esp.MODEM_LPCON.GetCLK_CONF_POWER_ST_CLK_I2C_MST_ST_MAP() | icgNogatingActive | icgNogatingModem
	case modemClockDomainCoex:
		return esp.MODEM_LPCON.GetCLK_CONF_POWER_ST_CLK_COEX_ST_MAP() | icgNogatingActive | icgNogatingModem
	case modemClockDomainWiFiPwr:
		return esp.MODEM_LPCON.GetCLK_CONF_POWER_ST_CLK_WIFIPWR_ST_MAP() | icgNogatingActive | icgNogatingModem
	}
	return 0
}

// Ported from hal/esp32c6/modem_clock_hal.c.
func modemClockSetClockDomainICGBitmap(domain c6ModemClockDomain, bitmap uint32) {
	switch domain {
	case modemClockDomainModemAPB:
		esp.MODEM_SYSCON.SetCLK_CONF_POWER_ST_CLK_MODEM_APB_ST_MAP(bitmap)
	case modemClockDomainModemPeriph:
		esp.MODEM_SYSCON.SetCLK_CONF_POWER_ST_CLK_MODEM_PERI_ST_MAP(bitmap)
	case modemClockDomainWiFi:
		esp.MODEM_SYSCON.SetCLK_CONF_POWER_ST_CLK_WIFI_ST_MAP(bitmap)
	case modemClockDomainBT:
		esp.MODEM_SYSCON.SetCLK_CONF_POWER_ST_CLK_BT_ST_MAP(bitmap)
	case modemClockDomainModemFE:
		esp.MODEM_SYSCON.SetCLK_CONF_POWER_ST_CLK_FE_ST_MAP(bitmap)
	case modemClockDomainIEEE802154:
		esp.MODEM_SYSCON.SetCLK_CONF_POWER_ST_CLK_ZB_ST_MAP(bitmap)
	case modemClockDomainLPAPB:
		esp.MODEM_LPCON.SetCLK_CONF_POWER_ST_CLK_LP_APB_ST_MAP(bitmap)
	case modemClockDomainI2CMaster:
		esp.MODEM_LPCON.SetCLK_CONF_POWER_ST_CLK_I2C_MST_ST_MAP(bitmap)
	case modemClockDomainCoex:
		esp.MODEM_LPCON.SetCLK_CONF_POWER_ST_CLK_COEX_ST_MAP(bitmap)
	case modemClockDomainWiFiPwr:
		esp.MODEM_LPCON.SetCLK_CONF_POWER_ST_CLK_WIFIPWR_ST_MAP(bitmap)
	}
}
