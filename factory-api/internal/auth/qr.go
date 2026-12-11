package auth

import (
	"errors"
	"strings"
)

// Eigener QR-Encoder (Entscheidung 30.11.2026, keine Abhängigkeit) für die
// otpauth://-URI der 2FA-Einrichtung: Byte-Modus, Fehlerkorrektur M,
// Versionen 1–10, Maske nach Strafpunkten (ISO/IEC 18004).
// Kopiert, nicht importiert, aus cms-template/internal/modules/users/qr.go
// (anderes Go-Modul); statt SVG gibt es eine Ausgabe fürs Terminal.

const qrMaxVersion = 10

// Blockstruktur bei Fehlerkorrektur M: Prüfbytes je Block, Anzahl der Blöcke
// und Gesamtzahl der Codewörter je Version (Index = Version).
var (
	qrECCPerBlockM = [...]int{0, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26}
	qrBlocksM      = [...]int{0, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5}
	qrAlignment    = [...][]int{nil, nil, {6, 18}, {6, 22}, {6, 26}, {6, 30}, {6, 34}, {6, 22, 38}, {6, 24, 42}, {6, 26, 46}, {6, 28, 50}}
)

var errQRTooLong = errors.New("qr: Daten zu lang für Version 10-M")

type qrCode struct {
	size   int
	dark   [][]bool
	isFunc [][]bool
}

// qrSize: Kantenlänge in Modulen.
func qrSize(version int) int { return version*4 + 17 }

// qrRawModules: Zahl der Module für Daten und Fehlerkorrektur (ohne Muster).
func qrRawModules(v int) int {
	n := (16*v+128)*v + 64
	if v >= 2 {
		align := v/7 + 2
		n -= (25*align-10)*align - 55
		if v >= 7 {
			n -= 36
		}
	}
	return n
}

func qrDataCodewords(v int) int {
	return qrRawModules(v)/8 - qrECCPerBlockM[v]*qrBlocksM[v]
}

// qrEncode kodiert data im Byte-Modus in der kleinsten passenden Version.
// mask = -1 wählt die Maske mit den wenigsten Strafpunkten.
func qrEncode(data []byte, mask int) (*qrCode, error) {
	version := 0
	for v := 1; v <= qrMaxVersion; v++ {
		countBits := 8
		if v >= 10 {
			countBits = 16
		}
		if 4+countBits+len(data)*8 <= qrDataCodewords(v)*8 {
			version = v
			break
		}
	}
	if version == 0 {
		return nil, errQRTooLong
	}

	// Bitstrom: Modus 0100, Länge, Bytes, Terminator, Auffüllen.
	var bits []bool
	put := func(val, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, (val>>i)&1 == 1)
		}
	}
	put(4, 4)
	if version >= 10 {
		put(len(data), 16)
	} else {
		put(len(data), 8)
	}
	for _, b := range data {
		put(int(b), 8)
	}
	capBits := qrDataCodewords(version) * 8
	put(0, min(4, capBits-len(bits)))
	put(0, (8-len(bits)%8)%8)
	for pad := 0xEC; len(bits) < capBits; pad ^= 0xEC ^ 0x11 {
		put(pad, 8)
	}
	codewords := make([]byte, len(bits)/8)
	for i, b := range bits {
		if b {
			codewords[i>>3] |= 1 << (7 - i&7)
		}
	}

	q := &qrCode{size: qrSize(version)}
	q.dark = make([][]bool, q.size)
	q.isFunc = make([][]bool, q.size)
	for i := range q.dark {
		q.dark[i] = make([]bool, q.size)
		q.isFunc[i] = make([]bool, q.size)
	}
	q.drawFunctionPatterns(version)
	q.drawCodewords(qrAddECC(codewords, version))

	if mask < 0 {
		best := -1
		for m := 0; m < 8; m++ {
			q.applyMask(m)
			q.drawFormat(m)
			if p := q.penalty(); best < 0 || p < best {
				best, mask = p, m
			}
			q.applyMask(m) // XOR: zurücknehmen
		}
	}
	if mask > 7 {
		return nil, errors.New("qr: ungültige Maske")
	}
	q.applyMask(mask)
	q.drawFormat(mask)
	return q, nil
}

func (q *qrCode) set(x, y int, dark bool) {
	q.dark[y][x] = dark
	q.isFunc[y][x] = true
}

func (q *qrCode) drawFunctionPatterns(version int) {
	for i := 0; i < q.size; i++ {
		q.set(6, i, i%2 == 0)
		q.set(i, 6, i%2 == 0)
	}
	q.drawFinder(3, 3)
	q.drawFinder(q.size-4, 3)
	q.drawFinder(3, q.size-4)
	pos := qrAlignment[version]
	for i := range pos {
		for j := range pos {
			if i == 0 && j == 0 || i == 0 && j == len(pos)-1 || i == len(pos)-1 && j == 0 {
				continue // überlappt ein Suchmuster
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					q.set(pos[i]+dx, pos[j]+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	q.drawFormat(0) // Platz reservieren, Werte folgen nach der Maskenwahl
	if version >= 7 {
		bits := qrVersionBits(version)
		for i := 0; i < 18; i++ {
			bit := (bits>>i)&1 == 1
			a, b := q.size-11+i%3, i/3
			q.set(a, b, bit)
			q.set(b, a, bit)
		}
	}
}

func (q *qrCode) drawFinder(cx, cy int) {
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			x, y := cx+dx, cy+dy
			if x >= 0 && x < q.size && y >= 0 && y < q.size {
				d := max(abs(dx), abs(dy))
				q.set(x, y, d != 2 && d != 4)
			}
		}
	}
}

// qrFormatBits: Fehlerkorrektur M (00) + Maske, BCH(15,5), XOR 0x5412.
func qrFormatBits(mask int) int {
	data := 0<<3 | mask
	rem := data
	for i := 0; i < 10; i++ {
		rem = rem<<1 ^ (rem>>9)*0x537
	}
	return (data<<10 | rem) ^ 0x5412
}

// qrVersionBits: Version (6 Bit) + BCH(18,6).
func qrVersionBits(version int) int {
	rem := version
	for i := 0; i < 12; i++ {
		rem = rem<<1 ^ (rem>>11)*0x1F25
	}
	return version<<12 | rem
}

func (q *qrCode) drawFormat(mask int) {
	bits := qrFormatBits(mask)
	bit := func(i int) bool { return (bits>>i)&1 == 1 }
	for i := 0; i <= 5; i++ {
		q.set(8, i, bit(i))
	}
	q.set(8, 7, bit(6))
	q.set(8, 8, bit(7))
	q.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		q.set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		q.set(q.size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		q.set(8, q.size-15+i, bit(i))
	}
	q.set(8, q.size-8, true) // immer dunkles Modul
}

// qrAddECC teilt die Daten in Blöcke, hängt Reed-Solomon-Prüfbytes an und
// verschachtelt alles spaltenweise.
func qrAddECC(data []byte, version int) []byte {
	nBlocks, eccLen := qrBlocksM[version], qrECCPerBlockM[version]
	raw := qrRawModules(version) / 8
	nShort := nBlocks - raw%nBlocks
	shortLen := raw / nBlocks // Datenbytes + Prüfbytes eines kurzen Blocks
	div := rsDivisor(eccLen)
	blocks := make([][]byte, nBlocks)
	k := 0
	for i := range blocks {
		n := shortLen - eccLen
		if i >= nShort {
			n++
		}
		dat := data[k : k+n]
		k += n
		b := append(append([]byte{}, dat...), rsRemainder(dat, div)...)
		if i < nShort {
			// Lücke, damit alle Blöcke gleich lang sind (beim Verschachteln übersprungen)
			b = append(b[:len(dat)], append([]byte{0}, b[len(dat):]...)...)
		}
		blocks[i] = b
	}
	out := make([]byte, 0, raw)
	for i := 0; i < len(blocks[0]); i++ {
		for j, b := range blocks {
			if i != shortLen-eccLen || j >= nShort {
				out = append(out, b[i])
			}
		}
	}
	return out
}

// Reed-Solomon über GF(256) mit Polynom 0x11D.
func gfMul(x, y byte) byte {
	var z int
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ (z>>7)*0x11D
		z ^= int(y>>i&1) * int(x)
	}
	return byte(z)
}

func rsDivisor(degree int) []byte {
	res := make([]byte, degree)
	res[degree-1] = 1
	root := byte(1)
	for i := 0; i < degree; i++ {
		for j := range res {
			res[j] = gfMul(res[j], root)
			if j+1 < degree {
				res[j] ^= res[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	return res
}

func rsRemainder(data, div []byte) []byte {
	res := make([]byte, len(div))
	for _, b := range data {
		f := b ^ res[0]
		copy(res, res[1:])
		res[len(res)-1] = 0
		for i, d := range div {
			res[i] ^= gfMul(d, f)
		}
	}
	return res
}

// drawCodewords setzt die Bits im Zickzack von rechts unten, zwei Spalten
// breit, und überspringt Funktionsmuster und die Zeitmuster-Spalte 6.
func (q *qrCode) drawCodewords(data []byte) {
	i := 0
	for right := q.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < q.size; vert++ {
			for j := 0; j < 2; j++ {
				x := right - j
				y := vert
				if (right+1)&2 == 0 {
					y = q.size - 1 - vert
				}
				if !q.isFunc[y][x] && i < len(data)*8 {
					q.dark[y][x] = data[i>>3]>>(7-i&7)&1 == 1
					i++
				}
			}
		}
	}
}

func (q *qrCode) applyMask(mask int) {
	for y := 0; y < q.size; y++ {
		for x := 0; x < q.size; x++ {
			var inv bool
			switch mask {
			case 0:
				inv = (x+y)%2 == 0
			case 1:
				inv = y%2 == 0
			case 2:
				inv = x%3 == 0
			case 3:
				inv = (x+y)%3 == 0
			case 4:
				inv = (x/3+y/2)%2 == 0
			case 5:
				inv = x*y%2+x*y%3 == 0
			case 6:
				inv = (x*y%2+x*y%3)%2 == 0
			case 7:
				inv = ((x+y)%2+x*y%3)%2 == 0
			}
			if inv && !q.isFunc[y][x] {
				q.dark[y][x] = !q.dark[y][x]
			}
		}
	}
}

// penalty: Strafpunkte N1–N4 nach ISO/IEC 18004 (Abschnitt 7.8.3).
func (q *qrCode) penalty() int {
	n := q.size
	at := func(x, y int, rows bool) bool {
		if rows {
			return q.dark[y][x]
		}
		return q.dark[x][y]
	}
	p := 0
	for _, rows := range []bool{true, false} {
		for y := 0; y < n; y++ {
			run := 1
			for x := 1; x <= n; x++ {
				if x < n && at(x, y, rows) == at(x-1, y, rows) {
					run++
					continue
				}
				if run >= 5 {
					p += 3 + run - 5 // N1
				}
				run = 1
			}
			p += finderPenalty(func(x int) bool { return at(x, y, rows) }, n)
		}
	}
	darkCount := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			c := q.dark[y][x]
			if c {
				darkCount++
			}
			if x < n-1 && y < n-1 && c == q.dark[y][x+1] && c == q.dark[y+1][x] && c == q.dark[y+1][x+1] {
				p += 3 // N2
			}
		}
	}
	total := n * n
	k := 0 // N4: je volle 5 % Abweichung von 50 % dunkel
	for abs(darkCount*20-total*10) > (k+1)*total {
		k++
	}
	return p + k*10
}

// finderPenalty (N3): 40 je Folge 1:1:3:1:1 mit vier hellen Modulen davor
// oder danach; außerhalb des Symbols gilt hell (Ruhezone).
func finderPenalty(at func(int) bool, n int) int {
	dark := func(x int) bool { return x >= 0 && x < n && at(x) }
	p := 0
	for x := 0; x+7 <= n; x++ {
		if !(dark(x) && !dark(x+1) && dark(x+2) && dark(x+3) && dark(x+4) && !dark(x+5) && dark(x+6)) {
			continue
		}
		before := !dark(x-1) && !dark(x-2) && !dark(x-3) && !dark(x-4)
		after := !dark(x+7) && !dark(x+8) && !dark(x+9) && !dark(x+10)
		if before || after {
			p += 40
		}
	}
	return p
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// Terminal liefert das Symbol mit 2 Modulen Ruhezone als Text für das
// Terminal: zwei Reihen je Zeile mit Unicode-Halbblöcken, hell auf dunkel
// umgekehrt, damit es auf dunklem wie hellem Hintergrund lesbar bleibt
// (helle Module = Block, Hintergrund des Terminals = dunkel).
func (q *qrCode) Terminal() string {
	const quiet = 2
	n := q.size + 2*quiet
	dark := func(x, y int) bool {
		x, y = x-quiet, y-quiet
		return x >= 0 && y >= 0 && x < q.size && y < q.size && q.dark[y][x]
	}
	var b strings.Builder
	for y := 0; y < n; y += 2 {
		for x := 0; x < n; x++ {
			top, bottom := !dark(x, y), y+1 < n && !dark(x, y+1)
			switch {
			case top && bottom:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bottom:
				b.WriteString("▄")
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// String: eine Zeile je Reihe, „#“ dunkel, „.“ hell (Testdaten).
func (q *qrCode) String() string {
	var b strings.Builder
	for _, row := range q.dark {
		for _, d := range row {
			if d {
				b.WriteByte('#')
			} else {
				b.WriteByte('.')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
