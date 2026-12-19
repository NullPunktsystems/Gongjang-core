package vector

import (
	"math"
	"strconv"
)

// appendFixed2 appends v formatted identically to strconv.AppendFloat(dst, v, 'f', 2, 64).
func appendFixed2(dst []byte, v float64) []byte {
	return appendFixedPrec(dst, v, 2, 100.0, 100)
}

// appendFixed3 appends v formatted identically to strconv.AppendFloat(dst, v, 'f', 3, 64).
func appendFixed3(dst []byte, v float64) []byte {
	return appendFixedPrec(dst, v, 3, 1000.0, 1000)
}

// appendFixed4 appends v formatted identically to strconv.AppendFloat(dst, v, 'f', 4, 64).
func appendFixed4(dst []byte, v float64) []byte {
	return appendFixedPrec(dst, v, 4, 10000.0, 10000)
}

// appendFixed6 appends v formatted identically to strconv.AppendFloat(dst, v, 'f', 6, 64).
func appendFixed6(dst []byte, v float64) []byte {
	return appendFixedPrec(dst, v, 6, 1000000.0, 1000000)
}

func appendFixedPrec(dst []byte, v float64, prec int, scaleF float64, scaleU uint64) []byte {
	neg := math.Signbit(v)
	av := v
	if neg {
		av = -v
	}
	if !(av < 1e8) { // NaN, Inf, or >= 1e8
		return strconv.AppendFloat(dst, v, 'f', prec, 64)
	}
	scaled := av * scaleF
	ip := uint64(scaled)
	frac := scaled - float64(ip)
	// Fall back to exact decimal rounding only near halfway ties (.5).
	if frac > 0.4999 && frac < 0.5001 {
		return strconv.AppendFloat(dst, v, 'f', prec, 64)
	}
	if frac >= 0.5 {
		ip++
	}
	whole := ip / scaleU
	rem := ip - whole*scaleU

	var buf [32]byte
	pos := len(buf)
	for i := 0; i < prec; i++ {
		pos--
		q := rem / 10
		buf[pos] = byte('0' + rem - q*10)
		rem = q
	}
	pos--
	buf[pos] = '.'
	if whole == 0 {
		pos--
		buf[pos] = '0'
	} else {
		for whole > 0 {
			pos--
			q := whole / 10
			buf[pos] = byte('0' + whole - q*10)
			whole = q
		}
	}
	if neg {
		pos--
		buf[pos] = '-'
	}
	return append(dst, buf[pos:]...)
}
