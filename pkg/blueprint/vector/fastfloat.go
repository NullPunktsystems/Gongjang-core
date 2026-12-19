package vector

import (
	"math"
	"strconv"
)

const digits100 = "00010203040506070809" +
	"10111213141516171819" +
	"20212223242526272829" +
	"30313233343536373839" +
	"40414243444546474849" +
	"50515253545556575859" +
	"60616263646566676869" +
	"70717273747576777879" +
	"80818283848586878889" +
	"90919293949596979899"

func appendSmallUint(dst []byte, u uint64) []byte {
	switch {
	case u < 10:
		return append(dst, byte('0'+u))
	case u < 100:
		i := u * 2
		return append(dst, digits100[i], digits100[i+1])
	case u < 1000:
		q := u / 100
		r := (u - q*100) * 2
		return append(dst, byte('0'+q), digits100[r], digits100[r+1])
	case u < 10000:
		q := (u / 100) * 2
		r := (u % 100) * 2
		return append(dst, digits100[q], digits100[q+1], digits100[r], digits100[r+1])
	default:
		return strconv.AppendUint(dst, u, 10)
	}
}

// appendFixed2 appends v formatted identically to strconv.AppendFloat(dst, v, 'f', 2, 64).
func appendFixed2(dst []byte, v float64) []byte {
	neg := math.Signbit(v)
	av := v
	if neg {
		av = -v
	}
	if !(av < 1e8) {
		return strconv.AppendFloat(dst, v, 'f', 2, 64)
	}
	scaled := av * 100.0
	ip := uint64(scaled)
	frac := scaled - float64(ip)
	if frac > 0.4999 && frac < 0.5001 {
		return strconv.AppendFloat(dst, v, 'f', 2, 64)
	}
	if frac >= 0.5 {
		ip++
	}
	if neg {
		dst = append(dst, '-')
	}
	whole := ip / 100
	rem := (ip - whole*100) * 2
	dst = appendSmallUint(dst, whole)
	return append(dst, '.', digits100[rem], digits100[rem+1])
}

// appendFixed3 appends v formatted identically to strconv.AppendFloat(dst, v, 'f', 3, 64).
func appendFixed3(dst []byte, v float64) []byte {
	neg := math.Signbit(v)
	av := v
	if neg {
		av = -v
	}
	if !(av < 1e8) {
		return strconv.AppendFloat(dst, v, 'f', 3, 64)
	}
	scaled := av * 1000.0
	ip := uint64(scaled)
	frac := scaled - float64(ip)
	if frac > 0.4999 && frac < 0.5001 {
		return strconv.AppendFloat(dst, v, 'f', 3, 64)
	}
	if frac >= 0.5 {
		ip++
	}
	if neg {
		dst = append(dst, '-')
	}
	whole := ip / 1000
	rem := ip - whole*1000
	d0 := rem / 100
	r2 := (rem - d0*100) * 2
	dst = appendSmallUint(dst, whole)
	return append(dst, '.', byte('0'+d0), digits100[r2], digits100[r2+1])
}

// appendFixed4 appends v formatted identically to strconv.AppendFloat(dst, v, 'f', 4, 64).
func appendFixed4(dst []byte, v float64) []byte {
	neg := math.Signbit(v)
	av := v
	if neg {
		av = -v
	}
	if !(av < 1e8) {
		return strconv.AppendFloat(dst, v, 'f', 4, 64)
	}
	scaled := av * 10000.0
	ip := uint64(scaled)
	frac := scaled - float64(ip)
	if frac > 0.4999 && frac < 0.5001 {
		return strconv.AppendFloat(dst, v, 'f', 4, 64)
	}
	if frac >= 0.5 {
		ip++
	}
	if neg {
		dst = append(dst, '-')
	}
	whole := ip / 10000
	rem := ip - whole*10000
	hi := (rem / 100) * 2
	lo := (rem % 100) * 2
	dst = appendSmallUint(dst, whole)
	return append(dst, '.', digits100[hi], digits100[hi+1], digits100[lo], digits100[lo+1])
}

// appendFixed6 appends v formatted identically to strconv.AppendFloat(dst, v, 'f', 6, 64).
func appendFixed6(dst []byte, v float64) []byte {
	neg := math.Signbit(v)
	av := v
	if neg {
		av = -v
	}
	if !(av < 1e8) {
		return strconv.AppendFloat(dst, v, 'f', 6, 64)
	}
	scaled := av * 1000000.0
	ip := uint64(scaled)
	frac := scaled - float64(ip)
	if frac > 0.4999 && frac < 0.5001 {
		return strconv.AppendFloat(dst, v, 'f', 6, 64)
	}
	if frac >= 0.5 {
		ip++
	}
	if neg {
		dst = append(dst, '-')
	}
	whole := ip / 1000000
	rem := ip - whole*1000000
	hi := (rem / 10000) * 2
	rem4 := rem % 10000
	mid := (rem4 / 100) * 2
	lo := (rem4 % 100) * 2
	dst = appendSmallUint(dst, whole)
	return append(dst, '.', digits100[hi], digits100[hi+1], digits100[mid], digits100[mid+1], digits100[lo], digits100[lo+1])
}
