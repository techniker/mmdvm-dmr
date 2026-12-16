package dmr

// Motorola Enhanced Privacy with ARC4 (algorithm 0x21) for voice.
//
// A Privacy Indicator (PI) header after the voice header carries the
// algorithm, the Motorola MFID (0x10), the key ID and a 32-bit message
// indicator (MI). Per superframe (bursts A..F, 18 AMBE frames) the RC4
// cipher is keyed with the 40-bit key followed by the MI (9 bytes); the
// first 256 keystream bytes are dropped and every frame takes the next 7
// bytes, whose first 49 bits are XORed onto the frame's 49 information
// bits (most significant bit first, as for Basic Privacy). After burst F
// the MI advances by 32 steps of the LFSR x^32 + x^4 + x^2 + 1.

// AlgARC4 is the PI header algorithm ID of Enhanced Privacy (ARC4).
const AlgARC4 uint8 = 0x21

// EPSuperframe is the keystream of one superframe: 7 bytes per AMBE frame.
type EPSuperframe [18][7]byte

// EPKeystream returns the keystream of the superframe keyed with key and mi.
func EPKeystream(key [5]byte, mi uint32) EPSuperframe {
	k := append(key[:0:0], key[:]...)
	k = append(k, byte(mi>>24), byte(mi>>16), byte(mi>>8), byte(mi))
	ks := rc4Stream(k, 256, 18*7)
	var out EPSuperframe
	for m, b := range ks {
		out[m/7][m%7] = b
	}
	return out
}

// rc4Stream returns n RC4 keystream bytes after dropping drop bytes.
func rc4Stream(key []byte, drop, n int) []byte {
	var s [256]byte
	for i := range s {
		s[i] = byte(i)
	}
	j := 0
	for i := 0; i < 256; i++ {
		j = (j + int(s[i]) + int(key[i%len(key)])) & 0xFF
		s[i], s[j] = s[j], s[i]
	}
	out := make([]byte, 0, n)
	i, j := 0, 0
	for c := 0; c < drop+n; c++ {
		i = (i + 1) & 0xFF
		j = (j + int(s[i])) & 0xFF
		s[i], s[j] = s[j], s[i]
		if c >= drop {
			out = append(out, s[(int(s[i])+int(s[j]))&0xFF])
		}
	}
	return out
}

// EPApply XORs 7 keystream bytes onto the information bits of an AMBE+2
// frame (encrypts and decrypts).
func EPApply(f [9]byte, ks [7]byte) [9]byte {
	var v uint64
	for _, b := range ks {
		v = v<<8 | uint64(b)
	}
	return xorAMBEInfo(f, v>>7) // first 49 of the 56 bits
}

// EPNextMI advances the message indicator to the next superframe.
func EPNextMI(mi uint32) uint32 {
	l := uint64(mi)
	for n := 0; n < 32; n++ {
		bit := (l>>31 ^ l>>3 ^ l>>1) & 1
		l = l<<1 | bit
	}
	return uint32(l)
}

// EncodePIHeader returns the PI header payload (10 bytes before the CRC)
// for Motorola Enhanced Privacy.
func EncodePIHeader(alg, keyID uint8, mi uint32, dst uint32) [10]byte {
	return [10]byte{alg, FIDMotorola, keyID, byte(mi >> 24), byte(mi >> 16), byte(mi >> 8), byte(mi),
		byte(dst >> 16), byte(dst >> 8), byte(dst)}
}
