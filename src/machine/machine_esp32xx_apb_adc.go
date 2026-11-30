//go:build esp32c3 || esp32c6

package machine

import (
	"device/esp"
	"errors"
)

// newRegI2C returns the regI2C for ESP32-C3 and ESP32-C6: hostID=0, drefInit=1.
// I2C_SAR_ADC_HOSTID = 0 per soc/esp32c6/include/soc/regi2c_saradc.h.
func newRegI2C() regI2C { return regI2C{hostID: 0, drefInit: 1} }

const (
	// atten11dB selects the ~0 .. 3.3 V input range.
	atten11dB = 3

	adcCalInitMin = uint32(1000)
	adcCalInitMax = uint32(4096)
)

func (a ADC) Configure(config ADCConfig) error {
	if _, _, ok := adcChannel(a.Pin); !ok {
		return errors.New("invalid ADC pin")
	}
	a.Pin.Configure(PinConfig{Mode: PinAnalog})
	return nil
}

// Get performs a single conversion and returns a 16-bit value.
// The raw 12-bit result (0..4095) is left-shifted by 4 to fill 16 bits.
func (a ADC) Get() uint16 {
	unit, ch, ok := adcChannel(a.Pin)
	if !ok {
		return 0
	}
	return uint16(adcOneshot(unit, ch)) << 4
}

// adcOneshot converts channel ch of unit (0 for ADC1, 1 for ADC2) and returns
// the raw 12-bit result. See adc_oneshot_hal_convert() in ESP-IDF hal/adc_oneshot_hal.c.
func adcOneshot(unit, ch uint32) uint32 {
	esp.APB_SARADC.SetONETIME_SAMPLE_SARADC1_ONETIME_SAMPLE(0)
	esp.APB_SARADC.SetONETIME_SAMPLE_SARADC2_ONETIME_SAMPLE(0)
	esp.APB_SARADC.SetONETIME_SAMPLE_ONETIME_CHANNEL(unit<<3 | ch)
	esp.APB_SARADC.SetONETIME_SAMPLE_ONETIME_ATTEN(atten11dB)
	esp.APB_SARADC.SetONETIME_SAMPLE_ONETIME_START(0)

	var raw uint32
	if unit == 0 {
		esp.APB_SARADC.SetINT_CLR_ADC1_DONE(1)
		esp.APB_SARADC.SetONETIME_SAMPLE_SARADC1_ONETIME_SAMPLE(1)
		esp.APB_SARADC.SetONETIME_SAMPLE_ONETIME_START(1)
		for esp.APB_SARADC.GetINT_RAW_ADC1_DONE() == 0 {
		}
		raw = esp.APB_SARADC.GetSAR1DATA_STATUS_SARADC1_DATA()
		esp.APB_SARADC.SetONETIME_SAMPLE_ONETIME_START(0)
		esp.APB_SARADC.SetONETIME_SAMPLE_SARADC1_ONETIME_SAMPLE(0)
	} else {
		// ADC2 converts only while the APB arbiter grants it the SAR.
		esp.APB_SARADC.SetARB_CTRL_APB_FORCE(1)
		esp.APB_SARADC.SetARB_CTRL_GRANT_FORCE(1)
		esp.APB_SARADC.SetINT_CLR_ADC2_DONE(1)
		esp.APB_SARADC.SetONETIME_SAMPLE_SARADC2_ONETIME_SAMPLE(1)
		esp.APB_SARADC.SetONETIME_SAMPLE_ONETIME_START(1)
		for esp.APB_SARADC.GetINT_RAW_ADC2_DONE() == 0 {
		}
		raw = esp.APB_SARADC.GetSAR2DATA_STATUS_SARADC2_DATA()
		esp.APB_SARADC.SetONETIME_SAMPLE_ONETIME_START(0)
		esp.APB_SARADC.SetONETIME_SAMPLE_SARADC2_ONETIME_SAMPLE(0)
		esp.APB_SARADC.SetARB_CTRL_APB_FORCE(0)
		esp.APB_SARADC.SetARB_CTRL_GRANT_FORCE(0)
	}
	return raw & 0xfff
}

// adcSelfCalibrate sets the ADC init code from the saved code or runs self-calibration.
// eFuse is not used because the ADC calibration fields are often unprogrammed.
func adcSelfCalibrate() {
	reg := newRegI2C()
	reg.sarEnable()

	code, ok := adcRestoreCode()
	if !ok {
		reg.calibrationInit(0)
		reg.calibrationPrepare(0)
		code = reg.calibrateBinarySearch(0, readADC1)
		code = min(max(code, adcCalInitMin), adcCalInitMax)
		adcSaveCode(code)
		reg.calibrationFinish(0)
	}

	// ESP-IDF uses the ADC1 init code for ADC2 too.
	for unit := uint8(0); unit < adcUnits; unit++ {
		reg.calibrationInit(unit)
		reg.calibrationPrepare(unit)
		reg.setCalibrationParam(unit, code)
		reg.calibrationFinish(unit)
	}
}

// readADC1 converts ADC1 channel 0 during self-calibration.
func readADC1() uint32 {
	return adcOneshot(0, 0)
}

// adcRestoreCode returns the calibration code that adcSaveCode stored before a reset.
func adcRestoreCode() (uint32, bool) {
	magic, store := adcCalRegs()
	if magic.Get() != adcCalMagic {
		return 0, false
	}
	code := store.Get()
	if code < adcCalInitMin || code > adcCalInitMax {
		return 0, false
	}
	return code, true
}

func adcSaveCode(code uint32) {
	magic, store := adcCalRegs()
	magic.Set(adcCalMagic)
	store.Set(code)
}
