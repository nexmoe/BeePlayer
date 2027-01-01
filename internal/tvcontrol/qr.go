package tvcontrol

import "errors"

const (
	qrSize       = 33 // Version 4.
	qrDataBytes  = 80 // Level L, one Reed–Solomon block.
	qrCheckBytes = 20
	qrQuietZone  = 4
)

// pairingQR encodes an ASCII pairing URL in byte mode using QR version 4-L.
// A dotted IPv4 URL with the maximum port and the full token fits this version.
func pairingQR(payload string) ([][]bool, error) {
	if len(payload) > qrDataBytes-2 {
		return nil, errors.New("pairing URL exceeds QR capacity")
	}
	var data [qrDataBytes]byte
	bit := 0
	put := func(value, count int) {
		for shift := count - 1; shift >= 0; shift-- {
			data[bit/8] |= byte(value>>shift&1) << (7 - bit%8)
			bit++
		}
	}
	put(0b0100, 4) // Byte mode.
	put(len(payload), 8)
	for i := range len(payload) {
		put(int(payload[i]), 8)
	}
	put(0, 4) // Terminator.
	for i := bit / 8; i < len(data); i++ {
		data[i] = [...]byte{0xec, 0x11}[(i-bit/8)%2]
	}
	codewords := append(data[:], qrParity(data[:])...)

	var modules [qrSize][qrSize]bool
	var reserved [qrSize][qrSize]bool
	set := func(x, y int, dark bool) {
		if x >= 0 && x < qrSize && y >= 0 && y < qrSize {
			modules[y][x], reserved[y][x] = dark, true
		}
	}
	for _, center := range [][2]int{{3, 3}, {qrSize - 4, 3}, {3, qrSize - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				ring := max(qrAbs(dx), qrAbs(dy))
				set(center[0]+dx, center[1]+dy, ring != 2 && ring != 4)
			}
		}
	}
	for i := 8; i < qrSize-8; i++ {
		set(i, 6, i%2 == 0)
		set(6, i, i%2 == 0)
	}
	for dy := -2; dy <= 2; dy++ {
		for dx := -2; dx <= 2; dx++ {
			set(26+dx, 26+dy, max(qrAbs(dx), qrAbs(dy)) != 1)
		}
	}

	const format = 0x77c4 // BCH-coded format bits for level L and mask 0.
	formatBit := func(i int) bool { return format>>i&1 != 0 }
	for i := range 6 {
		set(8, i, formatBit(i))
	}
	set(8, 7, formatBit(6))
	set(8, 8, formatBit(7))
	set(7, 8, formatBit(8))
	for i := 9; i < 15; i++ {
		set(14-i, 8, formatBit(i))
	}
	for i := range 8 {
		set(qrSize-1-i, 8, formatBit(i))
	}
	for i := 8; i < 15; i++ {
		set(8, qrSize-15+i, formatBit(i))
	}
	set(8, qrSize-8, true)

	bit = 0
	for right := qrSize - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for row := range qrSize {
			y := row
			if (right+1)&2 == 0 {
				y = qrSize - 1 - row
			}
			for x := right; x >= right-1; x-- {
				if reserved[y][x] {
					continue
				}
				dark := bit < len(codewords)*8 && codewords[bit/8]>>(7-bit%8)&1 != 0
				modules[y][x] = dark != ((x+y)%2 == 0) // Mask 0.
				bit++
			}
		}
	}

	size := qrSize + 2*qrQuietZone
	matrix := make([][]bool, size)
	for y := range matrix {
		matrix[y] = make([]bool, size)
		if y >= qrQuietZone && y < size-qrQuietZone {
			copy(matrix[y][qrQuietZone:], modules[y-qrQuietZone][:])
		}
	}
	return matrix, nil
}

func qrAbs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func qrParity(data []byte) []byte {
	// Construct the monic generator with roots 2^0 through 2^19 in GF(256).
	var divisor [qrCheckBytes]byte
	divisor[len(divisor)-1] = 1
	root := byte(1)
	for range divisor {
		for j := range divisor {
			divisor[j] = qrMultiply(divisor[j], root)
			if j+1 < len(divisor) {
				divisor[j] ^= divisor[j+1]
			}
		}
		root = qrMultiply(root, 2)
	}
	var remainder [qrCheckBytes]byte
	for _, b := range data {
		factor := b ^ remainder[0]
		copy(remainder[:], remainder[1:])
		remainder[len(remainder)-1] = 0
		for j, coefficient := range divisor {
			remainder[j] ^= qrMultiply(coefficient, factor)
		}
	}
	return remainder[:]
}

func qrMultiply(a, b byte) byte {
	var product byte
	for b != 0 {
		if b&1 != 0 {
			product ^= a
		}
		carry := a&0x80 != 0
		a <<= 1
		if carry {
			a ^= 0x1d // Low byte of the QR field polynomial 0x11d.
		}
		b >>= 1
	}
	return product
}
