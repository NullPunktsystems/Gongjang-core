package hwproto

import "testing"

func BenchmarkARINC429BNRRoundTrip(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		w := EncodeARINC429BNR(0133, 1, 92.5, 180.0, ARINC429SSMNormal)
		_, _, _, _, ok := DecodeARINC429BNR(w, 180.0)
		if !ok {
			b.Fatal("parity failed")
		}
	}
}

func BenchmarkDShotRoundTrip(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		f := EncodeDShot(0.65, true, true)
		_, _, _, ok := DecodeDShot(f, true)
		if !ok {
			b.Fatal("crc failed")
		}
	}
}

func BenchmarkJ1939EEC1RoundTrip(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		pl := EncodeJ1939EEC1(5500.0, 88.0)
		rpm, _ := DecodeJ1939EEC1(pl)
		if rpm < 5000 {
			b.Fatal("decode failed")
		}
	}
}
